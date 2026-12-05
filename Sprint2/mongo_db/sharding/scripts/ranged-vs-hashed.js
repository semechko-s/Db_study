// Run through mongos with the project's root-client.sh.
const admin = db.getSiblingDB("admin");
const config = db.getSiblingDB("config");
const databaseName = process.env.MONGO_APP_DATABASE || "service_center";
const database = db.getSiblingDB(databaseName);
const shards = ["shard1", "shard2"];
const documentCount = 120000;
const requestCount = 5000;
const runId = new ObjectId().toHexString();

if (admin.runCommand({ hello: 1 }).msg !== "isdbgrid") {
  throw new Error("Connect to mongos, not directly to a shard");
}
const available = admin.runCommand({ listShards: 1 });
worked(available);
assert.strictEqual(available.shards.length, 2, "Expected the project's two-shard cluster");
assert(shards.every(name => available.shards.some(shard => shard._id === name)));

function worked(result) {
  assert.strictEqual(result.ok, 1, EJSON.stringify(result));
}

function chunksFor(namespace) {
  const metadata = config.collections.findOne({ _id: namespace });
  return config.chunks.find({ uuid: metadata.uuid }).sort({ min: 1 }).toArray();
}

function prepare(name, key, middle) {
  const namespace = `${databaseName}.${name}`;
  worked(database.createCollection(name));
  const collection = database.getCollection(name);
  collection.createIndex(key);
  // Identical secondary indexes for the application filters in both variants.
  collection.createIndex({ pg_request_id: 1, created_at: -1 });
  collection.createIndex({ "author.pg_employee_id": 1, created_at: -1 });
  worked(admin.runCommand({ shardCollection: namespace, key }));
  sh.disableBalancing(namespace);
  let chunks = chunksFor(namespace);
  if (chunks.length === 1) {
    worked(admin.runCommand({ split: namespace, middle: { pg_request_id: middle } }));
    chunks = chunksFor(namespace);
  }
  assert.strictEqual(chunks.length, 2, "Expected two chunks");
  assert.strictEqual(Number(chunks[0].max.pg_request_id), Number(middle));
  // Place one chunk on each shard before loading documents.
  chunks.forEach((chunk, index) => {
    if (chunk.shard !== shards[index]) {
      worked(admin.runCommand({
        moveChunk: namespace, bounds: [chunk.min, chunk.max], to: shards[index], _waitForDelete: true
      }));
    }
  });
  return collection;
}

function seed(collection) {
  const start = Date.parse("2025-01-01T00:00:00Z");
  for (let offset = 0; offset < documentCount; offset += 1000) {
    const documents = [];
    for (let i = offset; i < offset + 1000; i++) {
      documents.push({
        _id: NumberInt(i + 1),
        pg_request_id: NumberInt(i % requestCount + 1),
        type: "comment_added",
        created_at: new Date(start + i * 1000),
        author: { pg_employee_id: NumberInt(i % 1000 + 1) },
        payload: { text: "Diagnostic appointment confirmed" }
      });
    }
    collection.insertMany(documents, { ordered: true });
  }
  assert.strictEqual(collection.countDocuments({}), documentCount);
}

function shardNames(value, names = new Set()) {
  if (Array.isArray(value)) value.forEach(item => shardNames(item, names));
  else if (value && typeof value === "object") {
    if (typeof value.shardName === "string") names.add(value.shardName);
    Object.values(value).forEach(item => shardNames(item, names));
  }
  return [...names].sort();
}

const queries = [
  { name: "equality", filter: { pg_request_id: NumberInt(42) }, count: 24, rangedShards: 1 },
  { name: "narrow_range", filter: { pg_request_id: { $gte: NumberInt(1), $lt: NumberInt(101) } }, count: 2400, rangedShards: 1 },
  { name: "cross_boundary", filter: { pg_request_id: { $gte: NumberInt(2401), $lt: NumberInt(2601) } }, count: 4800, rangedShards: 2 },
  { name: "without_key", filter: { "author.pg_employee_id": NumberInt(42) }, count: 120, rangedShards: 2 }
];

function measure(collection, query, mode) {
  const runs = [];
  for (let run = 0; run <= 5; run++) {
    const explain = collection.find(query.filter).explain("executionStats");
    const stats = explain.executionStats;
    const routed = shardNames(explain.queryPlanner.winningPlan);
    const expectedShards = mode === "ranged" ? query.rangedShards : (query.name === "equality" ? 1 : 2);
    assert.strictEqual(routed.length, expectedShards, `${mode}/${query.name}: unexpected routing`);
    assert.strictEqual(stats.nReturned, query.count, `${mode}/${query.name}: unexpected result`);
    if (run > 0) {
      runs.push({
        shards: routed, nReturned: stats.nReturned, executionTimeMillis: stats.executionTimeMillis,
        totalDocsExamined: stats.totalDocsExamined, totalKeysExamined: stats.totalKeysExamined
      });
    }
  }
  const times = runs.map(run => run.executionTimeMillis).sort((a, b) => a - b);
  return { name: query.name, filter: query.filter, medianExecutionTimeMillis: times[2], runs };
}

const variants = [];
for (const [mode, key, middle] of [
  ["ranged", { pg_request_id: 1 }, NumberInt(2501)],
  ["hashed", { pg_request_id: "hashed" }, NumberLong("0")]
]) {
  const name = `request_events_${mode}_${runId}`;
  const collection = prepare(name, key, middle);
  seed(collection);
  const distribution = collection.aggregate([
    { $collStats: { storageStats: {} } },
    { $project: { _id: 0, shard: 1, count: "$storageStats.count" } },
    { $sort: { shard: 1 } }
  ]).toArray();
  assert.strictEqual(distribution.length, 2);
  assert.strictEqual(distribution.reduce((sum, row) => sum + Number(row.count), 0), documentCount);
  assert(distribution.every(row => Number(row.count) > 0));
  variants.push({
    mode, namespace: `${databaseName}.${name}`, key,
    chunks: chunksFor(`${databaseName}.${name}`).map(chunk => ({ min: chunk.min, max: chunk.max, shard: chunk.shard })),
    distribution, queries: queries.map(query => measure(collection, query, mode))
  });
}

print(EJSON.stringify({
  serverVersion: db.version(), documentsPerCollection: documentCount,
  distinctRequestIds: requestCount, eventsPerRequest: 24, warmupsPerQuery: 1,
  measuredRunsPerQuery: 5, variants
}, null, 2));
