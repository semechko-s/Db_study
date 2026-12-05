#!/usr/bin/env bash
cd "$(dirname "$0")/.." || exit
docker exec -i mongo-service-center mongosh --quiet service_center <<'JS'
const [a, b, c] = [ObjectId(), ObjectId(), ObjectId()];

db.equipment_models.insertMany([
  { _id: a, type: "laptop", manufacturer: "Demo", model: "A", model_key: "demo|a", specs: {} },
  { _id: b, type: "laptop", manufacturer: "Demo", model: "B", model_key: "demo|b", specs: {} },
  { _id: c, type: "laptop", manufacturer: "Demo", model: "C", model_key: "demo|c", specs: {} }
]);

db.parts_catalog.insertMany([
  { pg_part_id: NumberLong("1"), category: "battery", attributes: {}, compatible_model_ids: [a, b] },
  { pg_part_id: NumberLong("2"), category: "adapter", attributes: {}, compatible_model_ids: [a] }
]);

printjson({
  models: db.equipment_models.countDocuments(),
  parts: db.parts_catalog.countDocuments()
});
JS
sleep 5
export MONGODB_URI=mongodb://localhost:27017
go run . compatibility-report &&
go run . compatibility-report-refresh &&
go run . compatibility-report-saved
