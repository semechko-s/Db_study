package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"slices"
	"sort"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const (
	collectionName = "request_events_go_lab"
	shardKey       = "pg_request_id"
	splitPoint     = 100
	reads          = 200
)

type chunk struct {
	Min   bson.M `bson:"min"`
	Max   bson.M `bson:"max"`
	Shard string `bson:"shard"`
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	database := os.Getenv("MONGO_APP_DATABASE")
	if database == "" {
		database = "service_center"
	}
	username, password := os.Getenv("MONGO_ROOT_USERNAME"), os.Getenv("MONGO_ROOT_PASSWORD")
	if username == "" || password == "" {
		return fmt.Errorf("set MONGO_ROOT_USERNAME and MONGO_ROOT_PASSWORD")
	}
	port := os.Getenv("MONGOS_PORT")
	if port == "" {
		port = "27020"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	client, err := mongo.Connect(ctx, options.Client().
		ApplyURI("mongodb://127.0.0.1:"+port).
		SetAuth(options.Credential{Username: username, Password: password, AuthSource: "admin"}))
	if err != nil {
		return err
	}
	defer client.Disconnect(context.Background())

	// These are the shard names configured by the project's Compose scripts.
	shards := []string{"shard1", "shard2"}
	collection := client.Database(database).Collection(collectionName)
	chunks, err := prepare(ctx, client, collection, shards)
	if err != nil {
		return err
	}
	fmt.Println("Chunks (inclusive min, exclusive max):")
	for _, item := range chunks {
		fmt.Printf("  [%s, %s) -> %s\n", boundName(item.Min[shardKey]), boundName(item.Max[shardKey]), item.Shard)
	}

	targeted := bson.M{shardKey: 10}
	scatter := bson.M{"type": "comment_added"}
	if err := checkRoute(ctx, collection, "targeted", targeted, []string{chunks[0].Shard}); err != nil {
		return err
	}
	if err := checkRoute(ctx, collection, "scatter-gather", scatter, shards); err != nil {
		return err
	}

	return measureHotRange(ctx, collection, chunks[0].Shard, shards)
}

func prepare(ctx context.Context, client *mongo.Client, collection *mongo.Collection, shards []string) ([]chunk, error) {
	key := bson.D{{Key: shardKey, Value: 1}}
	_, err := collection.Indexes().CreateOne(ctx, mongo.IndexModel{Keys: key})
	if err != nil {
		return nil, err
	}

	admin := client.Database("admin")
	config := client.Database("config")
	namespace := collection.Database().Name() + "." + collection.Name()
	if err := admin.RunCommand(ctx, bson.D{
		{Key: "shardCollection", Value: namespace}, {Key: "key", Value: key},
	}).Err(); err != nil {
		return nil, fmt.Errorf("shardCollection: %w", err)
	}

	chunks, err := readChunks(ctx, config, namespace)
	if err != nil {
		return nil, err
	}
	if len(chunks) == 1 {
		if err := admin.RunCommand(ctx, bson.D{
			{Key: "split", Value: namespace}, {Key: "middle", Value: bson.M{shardKey: splitPoint}},
		}).Err(); err != nil {
			return nil, fmt.Errorf("split: %w", err)
		}
		chunks, err = readChunks(ctx, config, namespace)
		if err != nil {
			return nil, err
		}
	}
	if len(chunks) != 2 || chunks[0].Max[shardKey] != int32(splitPoint) {
		return nil, fmt.Errorf("expected two chunks split at %d", splitPoint)
	}
	if chunks[0].Shard == chunks[1].Shard {
		destination := shards[0]
		if destination == chunks[0].Shard {
			destination = shards[1]
		}
		if err := admin.RunCommand(ctx, bson.D{
			{Key: "moveChunk", Value: namespace},
			{Key: "find", Value: bson.M{shardKey: splitPoint}},
			{Key: "to", Value: destination},
		}).Err(); err != nil {
			return nil, fmt.Errorf("moveChunk: %w", err)
		}
		chunks[1].Shard = destination
	}

	// Upsert inserts missing events and keeps existing events on a repeat run.
	writes := make([]mongo.WriteModel, 0, 200)
	for id := 0; id < 200; id++ {
		writes = append(writes, mongo.NewUpdateOneModel().
			SetFilter(bson.M{"_id": id, shardKey: id}).
			SetUpdate(bson.M{"$setOnInsert": bson.M{"type": "comment_added"}}).
			SetUpsert(true))
	}
	_, err = collection.BulkWrite(ctx, writes)
	return chunks, err
}

func readChunks(ctx context.Context, config *mongo.Database, namespace string) ([]chunk, error) {
	var metadata struct {
		UUID primitive.Binary `bson:"uuid"`
	}
	err := config.Collection("collections").FindOne(ctx, bson.M{"_id": namespace}).Decode(&metadata)
	if err != nil {
		return nil, fmt.Errorf("read config.collections: %w", err)
	}

	cursor, err := config.Collection("chunks").Find(ctx, bson.M{"uuid": metadata.UUID},
		options.Find().SetSort(bson.D{{Key: "min", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("read config.chunks: %w", err)
	}
	var chunks []chunk
	err = cursor.All(ctx, &chunks)
	return chunks, err
}

func boundName(value any) string {
	switch value.(type) {
	case primitive.MinKey:
		return "MinKey"
	case primitive.MaxKey:
		return "MaxKey"
	default:
		return fmt.Sprint(value)
	}
}

func checkRoute(ctx context.Context, collection *mongo.Collection, label string, filter bson.M, expected []string) error {
	command := bson.D{
		{Key: "explain", Value: bson.D{
			{Key: "find", Value: collection.Name()}, {Key: "filter", Value: filter},
		}},
		{Key: "verbosity", Value: "queryPlanner"},
	}
	result, err := collection.Database().RunCommand(ctx, command).Raw()
	if err != nil {
		return err
	}

	planShards, ok := result.Lookup("queryPlanner", "winningPlan", "shards").ArrayOK()
	if !ok {
		return fmt.Errorf("%s: explain did not return a shard list", label)
	}
	routedShards, err := planShards.Values()
	if err != nil {
		return err
	}
	var actual []string
	for _, shard := range routedShards {
		actual = append(actual, shard.Document().Lookup("shardName").StringValue())
	}
	sort.Strings(actual)
	if !slices.Equal(actual, expected) {
		return fmt.Errorf("%s: expected %v, got %v", label, expected, actual)
	}
	fmt.Printf("PASS %s %v -> %v\n", label, filter, actual)
	return nil
}

func measureHotRange(ctx context.Context, collection *mongo.Collection, owner string, shards []string) error {
	before, err := indexReads(ctx, collection)
	if err != nil {
		return err
	}

	filter := bson.M{shardKey: bson.M{"$gte": 10, "$lt": 20}}
	find := options.Find().SetHint(bson.D{{Key: shardKey, Value: 1}})
	for i := 0; i < reads; i++ {
		cursor, err := collection.Find(ctx, filter, find)
		if err != nil {
			return err
		}
		var documents []bson.M
		if err := cursor.All(ctx, &documents); err != nil {
			return err
		}
		if len(documents) != 10 {
			return fmt.Errorf("hot query returned %d documents, expected 10", len(documents))
		}
	}

	after, err := indexReads(ctx, collection)
	if err != nil {
		return err
	}
	fmt.Printf("Hot range %v, %d reads:\n", filter, reads)
	for _, shard := range shards {
		start, hasBefore := before[shard]
		end, hasAfter := after[shard]
		if !hasBefore || !hasAfter {
			return fmt.Errorf("missing index statistics for %s", shard)
		}
		delta := end - start
		fmt.Printf("  %s: %d -> %d (delta %+d)\n", shard, start, end, delta)
		expected := int64(0)
		if shard == owner {
			expected = reads
		}
		if delta != expected {
			return fmt.Errorf("%s: expected index usage delta %d, got %d", shard, expected, delta)
		}
	}
	return nil
}

func indexReads(ctx context.Context, collection *mongo.Collection) (map[string]int64, error) {
	cursor, err := collection.Aggregate(ctx, mongo.Pipeline{
		{{Key: "$indexStats", Value: bson.D{}}},
		{{Key: "$match", Value: bson.M{"name": shardKey + "_1"}}},
	})
	if err != nil {
		return nil, err
	}
	var rows []struct {
		Shard    string `bson:"shard"`
		Accesses struct {
			Ops int64 `bson:"ops"`
		} `bson:"accesses"`
	}
	if err := cursor.All(ctx, &rows); err != nil {
		return nil, err
	}
	result := make(map[string]int64)
	for _, row := range rows {
		result[row.Shard] = row.Accesses.Ops
	}
	return result, nil
}
