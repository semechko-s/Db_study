function requireEnvironmentVariable(name) {
  const value = process.env[name];

  if (!value) {
    throw new Error(`${name} is required`);
  }

  return value;
}

const databaseName = requireEnvironmentVariable("MONGO_APP_DATABASE");
const collectionName = requireEnvironmentVariable("MONGO_DEMO_COLLECTION");
const requestedDocumentCount = Number(requireEnvironmentVariable("MONGO_SEED_DOCUMENTS"));

if (!Number.isInteger(requestedDocumentCount) || requestedDocumentCount <= 0) {
  throw new Error("MONGO_SEED_DOCUMENTS must be a positive integer");
}

const collection = db.getSiblingDB(databaseName)[collectionName];

const baseTimestamp = Date.parse("2025-01-01T00:00:00Z");
const batchSize = 1000;
const requestCount = 5000;
const employeeCount = 1000;

for (let start = 0; start < requestedDocumentCount; start += batchSize) {
  const end = Math.min(start + batchSize, requestedDocumentCount);
  const operations = [];

  for (let index = start; index < end; index += 1) {
    const requestId = NumberInt(index % requestCount + 1);
    const employeeId = NumberInt(index % employeeCount + 1);
    const createdAt = new Date(baseTimestamp + index * 1000);

    const document = {
      pg_request_id: requestId,
      type: "comment_added",
      created_at: createdAt,
      author: {
        pg_employee_id: employeeId
      },
      payload: {
        text: "Diagnostic appointment confirmed"
      }
    };

    operations.push({
      updateOne: {
        filter: {
          pg_request_id: requestId,
          created_at: createdAt
        },
        update: { $setOnInsert: document },
        upsert: true
      }
    });
  }

  collection.bulkWrite(operations, { ordered: false });
  print(`Processed ${end} of ${requestedDocumentCount} documents.`);
}

printjson({
  requestedDocumentCount,
  actualDocumentCount: collection.countDocuments({})
});
