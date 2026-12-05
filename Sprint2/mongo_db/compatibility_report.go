package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const compatibilityReportCollection = "model_compatibility_report"

type compatibilityRow struct {
	Manufacturer string `bson:"manufacturer" json:"manufacturer"`
	Model        string `bson:"model" json:"model"`
	PartCount    int64  `bson:"part_count" json:"part_count"`
}

func compatibilityPipeline() mongo.Pipeline {
	return mongo.Pipeline{
		{{Key: "$lookup", Value: bson.M{
			"from": "parts_catalog", "localField": "_id",
			"foreignField": "compatible_model_ids", "as": "parts",
		}}},
		{{Key: "$unwind", Value: bson.M{
			"path": "$parts", "preserveNullAndEmptyArrays": true,
		}}},
		{{Key: "$group", Value: bson.M{
			"_id":          "$_id",
			"manufacturer": bson.M{"$first": "$manufacturer"},
			"model":        bson.M{"$first": "$model"},
			"part_count": bson.M{"$sum": bson.M{"$cond": bson.A{
				bson.M{"$eq": bson.A{bson.M{"$type": "$parts._id"}, "missing"}}, 0, 1,
			}}},
		}}},
	}
}

func refreshCompatibilityReport(ctx context.Context, db *mongo.Database) error {
	staging := "model_report_tmp_" + primitive.NewObjectID().Hex()
	if err := db.CreateCollection(ctx, staging); err != nil {
		return fmt.Errorf("create staging collection: %w", err)
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := db.Collection(staging).Drop(cleanupCtx); err != nil {
			fmt.Fprintf(os.Stderr, "remove staging collection %s: %v\n", staging, err)
		}
	}()

	pipeline := append(compatibilityPipeline(), bson.D{{Key: "$merge", Value: bson.M{
		"into": staging, "on": "_id", "whenMatched": "replace", "whenNotMatched": "insert",
	}}})
	cursor, err := db.Collection("equipment_models").Aggregate(ctx, pipeline)
	if err != nil {
		return fmt.Errorf("merge compatibility report: %w", err)
	}
	// A pipeline ending in $merge writes results on the server and returns no rows.
	var rows []bson.Raw
	if err := cursor.All(ctx, &rows); err != nil {
		return fmt.Errorf("complete report aggregation: %w", err)
	}

	return db.Client().Database("admin").RunCommand(ctx, bson.D{
		{Key: "renameCollection", Value: db.Name() + "." + staging},
		{Key: "to", Value: db.Name() + "." + compatibilityReportCollection},
		{Key: "dropTarget", Value: true},
	}).Err()
}

func printCompatibilityReport(ctx context.Context, db *mongo.Database, saved bool) error {
	load := func() ([]compatibilityRow, error) { return loadCompatibilityReport(ctx, db, saved) }
	var rows []compatibilityRow
	var err error
	var cache *reportCache
	if !saved {
		cache = openReportCache(db.Name())
	}
	if cache == nil {
		rows, err = load()
	} else {
		defer cache.client.Close()
		rows, err = cachedCompatibilityReport(ctx, cache, load)
	}
	if err != nil {
		return fmt.Errorf("read compatibility report from MongoDB: %w", err)
	}
	fmt.Println("manufacturer\tmodel\tpart_count")
	for _, row := range rows {
		fmt.Printf("%s\t%s\t%d\n", row.Manufacturer, row.Model, row.PartCount)
	}
	return nil
}

func loadCompatibilityReport(ctx context.Context, db *mongo.Database, saved bool) ([]compatibilityRow, error) {
	order := bson.D{{Key: "manufacturer", Value: 1}, {Key: "model", Value: 1}, {Key: "_id", Value: 1}}
	var cursor *mongo.Cursor
	var err error
	if saved {
		cursor, err = db.Collection(compatibilityReportCollection).Find(ctx, bson.D{}, options.Find().SetSort(order))
	} else {
		pipeline := append(compatibilityPipeline(), bson.D{{Key: "$sort", Value: order}})
		cursor, err = db.Collection("equipment_models").Aggregate(ctx, pipeline)
	}
	if err != nil {
		return nil, err
	}
	rows := make([]compatibilityRow, 0)
	if err := cursor.All(ctx, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}
