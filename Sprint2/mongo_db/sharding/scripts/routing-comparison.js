function requireEnvironmentVariable(name) {
  const value = process.env[name];

  if (!value) {
    throw new Error(`${name} is required`);
  }

  return value;
}

function collectShardNames(value, names = new Set()) {
  if (Array.isArray(value)) {
    value.forEach((item) => collectShardNames(item, names));
    return names;
  }

  if (!value || typeof value !== "object") {
    return names;
  }

  if (typeof value.shardName === "string") {
    names.add(value.shardName);
  }

  Object.values(value).forEach((item) => collectShardNames(item, names));
  return names;
}

function summarize(explain) {
  const executionStats = explain.executionStats || {};

  return {
    shards: Array.from(collectShardNames(explain)).sort(),
    nReturned: executionStats.nReturned,
    executionTimeMillis: executionStats.executionTimeMillis,
    totalKeysExamined: executionStats.totalKeysExamined,
    totalDocsExamined: executionStats.totalDocsExamined
  };
}

const databaseName = requireEnvironmentVariable("MONGO_APP_DATABASE");
const collectionName = requireEnvironmentVariable("MONGO_DEMO_COLLECTION");
const collection = db.getSiblingDB(databaseName)[collectionName];
const targetedFilter = {
  pg_request_id: 1
};

const scatterGatherFilter = {
  type: "comment_added"
};

const targetedExplain = collection.find(targetedFilter).explain("executionStats");
const scatterGatherExplain = collection.find(scatterGatherFilter).explain("executionStats");

printjson({
  shardKey: { pg_request_id: "hashed" },
  targeted: {
    filter: targetedFilter,
    summary: summarize(targetedExplain)
  },
  scatterGather: {
    filter: scatterGatherFilter,
    summary: summarize(scatterGatherExplain)
  }
});