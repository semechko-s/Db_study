package main

import (
	"context"
	"database/sql"
	"os"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"service-center/interface/backend"
)

// Rebuild missing demo catalog links on retry, using actual PostgreSQL part IDs.
func initDemo(ctx context.Context, db *mongo.Database) error {
	pg, err := sql.Open("postgres", os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer pg.Close()
	if err = createIndexes(ctx, db); err != nil {
		return err
	}
	if err = backend.SeedDemo(ctx, pg); err != nil {
		return err
	}
	rows, err := pg.QueryContext(ctx, `SELECT DISTINCT e.type,e.manufacturer,e.model,p.id,p.name
 FROM equipment e JOIN part p ON p.article='DEMO-'||e.model WHERE e.serial_number LIKE 'DEMO-%'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, brand, model, name string
		var id int64
		if err = rows.Scan(&kind, &brand, &model, &id, &name); err != nil {
			return err
		}
		var record struct {
			ID primitive.ObjectID `bson:"_id"`
		}
		err = db.Collection("equipment_models").FindOneAndUpdate(ctx, bson.M{"model_key": "demo|" + brand + "|" + model},
			bson.M{"$setOnInsert": bson.M{"type": kind, "manufacturer": brand, "model": model, "specs": bson.M{}}},
			options.FindOneAndUpdate().SetUpsert(true).SetReturnDocument(options.After)).Decode(&record)
		if err != nil {
			return err
		}
		_, err = db.Collection("parts_catalog").UpdateOne(ctx, bson.M{"pg_part_id": id},
			bson.M{"$setOnInsert": bson.M{"category": name, "attributes": bson.M{}, "compatible_model_ids": bson.A{record.ID}}},
			options.Update().SetUpsert(true))
		if err != nil {
			return err
		}
	}
	return rows.Err()
}
