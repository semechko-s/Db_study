// ID берутся из реально вставленных PostgreSQL-строк.
const ids = JSON.parse(process.env.API_DEMO_IDS);
const target = db.getSiblingDB(process.env.MONGO_APP_DATABASE || "service_center");
const modelID = new ObjectId();
target.equipment_models.insertOne({
  _id: modelID, type: "Ноутбук", manufacturer: "Demo", model: modelID.toHexString(),
  model_key: "demo|" + modelID.toHexString(), specs: {}
});
target.parts_catalog.insertOne({
  pg_part_id: NumberLong(String(ids.part_id)), category: "Demo", attributes: {},
  compatible_model_ids: [modelID]
});
target.diagnostic_reports.insertOne({
  pg_request_id: NumberLong(String(ids.request_id)), pg_diagnosis_id: NumberLong(String(ids.diagnosis_id)),
  revision: NumberLong("1"), kind: "initial", checks: [], found_faults: [], attachments: []
});
target.request_events.insertOne({
  pg_request_id: NumberLong(String(ids.request_id)), type: "diagnosis_recorded", created_at: new Date(),
  author: {pg_employee_id: NumberLong(String(ids.employee_id))}, payload: {}
});
print("MongoDB: модель, совместимая запчасть, протокол и событие добавлены");
