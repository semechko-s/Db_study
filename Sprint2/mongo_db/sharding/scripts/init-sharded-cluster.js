function requireEnvironmentVariable(name) {
  const value = process.env[name];

  if (!value) {
    throw new Error(`${name} is required`);
  }

  return value;
}

const shard1ReplicaSet = requireEnvironmentVariable("MONGO_SHARD1_REPLICA_SET");
const shard2ReplicaSet = requireEnvironmentVariable("MONGO_SHARD2_REPLICA_SET");
const applicationDatabaseName = requireEnvironmentVariable("MONGO_APP_DATABASE");
const applicationUsername = requireEnvironmentVariable("MONGO_APP_USERNAME");
const applicationPassword = requireEnvironmentVariable("MONGO_APP_PASSWORD");
const analystUsername = requireEnvironmentVariable("MONGO_ANALYST_USERNAME");
const analystPassword = requireEnvironmentVariable("MONGO_ANALYST_PASSWORD");
const collectionName = requireEnvironmentVariable("MONGO_DEMO_COLLECTION");
const adminDatabase = db.getSiblingDB("admin");

function addShardIfMissing(shardName, connectionString) {
  const shards = adminDatabase.runCommand({ listShards: 1 }).shards;

  if (!shards.some((shard) => shard._id === shardName)) {
    printjson(adminDatabase.runCommand({
      addShard: connectionString,
      name: shardName
    }));
  }
}

addShardIfMissing("shard1", `${shard1ReplicaSet}/shard1:27017`);
addShardIfMissing("shard2", `${shard2ReplicaSet}/shard2:27017`);

const applicationDatabase = db.getSiblingDB(applicationDatabaseName);

if (applicationDatabase.getUser(applicationUsername)) {
  applicationDatabase.updateUser(applicationUsername, {
    pwd: applicationPassword,
    roles: [{ role: "readWrite", db: applicationDatabaseName }]
  });
} else {
  applicationDatabase.createUser({
    user: applicationUsername,
    pwd: applicationPassword,
    roles: [{ role: "readWrite", db: applicationDatabaseName }]
  });
}

if (applicationDatabase.getUser(analystUsername)) {
  applicationDatabase.updateUser(analystUsername, {
    pwd: analystPassword,
    roles: [{ role: "read", db: applicationDatabaseName }]
  });
} else {
  applicationDatabase.createUser({
    user: analystUsername,
    pwd: analystPassword,
    roles: [{ role: "read", db: applicationDatabaseName }]
  });
}

const validator = {
  $jsonSchema: {
    bsonType: "object",
    required: ["pg_request_id", "type", "created_at", "author", "payload"],
    properties: {
      pg_request_id: { bsonType: "int" },
      type: { bsonType: "string", minLength: 1 },
      created_at: { bsonType: "date" },
      author: {
        bsonType: "object",
        required: ["pg_employee_id"],
        properties: {
          pg_employee_id: { bsonType: "int" }
        }
      },
      payload: {
        bsonType: "object",
        required: ["text"],
        properties: {
          text: { bsonType: "string" }
        }
      }
    }
  }
};

if (applicationDatabase.getCollectionNames().includes(collectionName)) {
  applicationDatabase.runCommand({
    collMod: collectionName,
    validator,
    validationLevel: "strict",
    validationAction: "error"
  });
} else {
  applicationDatabase.createCollection(collectionName, {
    validator,
    validationLevel: "strict",
    validationAction: "error"
  });
}

const collection = applicationDatabase[collectionName];

// Хешированный индекс для выбранного shard key.
collection.createIndex(
  { pg_request_id: "hashed" },
  { name: "ix_pg_request_id_hashed" }
);

// История событий конкретной заявки по времени.
collection.createIndex(
  { pg_request_id: 1, created_at: -1 },
  { name: "ix_request_created_at" }
);

// История действий конкретного сотрудника по времени.
collection.createIndex(
  { "author.pg_employee_id": 1, created_at: -1 },
  { name: "ix_employee_created_at" }
);

const namespace = `${applicationDatabaseName}.${collectionName}`;
const collectionMetadata = db.getSiblingDB("config").collections.findOne({ _id: namespace });

if (!collectionMetadata || collectionMetadata.dropped) {
  printjson(adminDatabase.runCommand({
    shardCollection: namespace,
    key: { pg_request_id: "hashed" }
  }));
}

print(`Initialized sharded collection: ${namespace}`);
