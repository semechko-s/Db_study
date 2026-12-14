package main

import (
	"context"
	"errors"
	"os"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	taskQueueKey     = "db-study:queue:pending"
	taskKeyPrefix    = "db-study:queue:task:"
	taskQueueTimeout = 2 * time.Second

	taskStatusQueued  = "queued"
	taskStatusClaimed = "claimed"
)

// Task описывает задачу оперативной очереди.
type Task struct {
	RequestID  int64  `json:"request_id"`
	Priority   int    `json:"priority"`
	Status     string `json:"status"`
	EmployeeID int64  `json:"employee_id,omitempty"`
	CreatedAt  string `json:"created_at"`
	ClaimedAt  string `json:"claimed_at,omitempty"`
}

// TaskQueue предоставляет операции над очередью Redis.
type TaskQueue struct {
	client *redis.Client
}

// openTaskQueue создаёт подключение к Redis
// и проверяет доступность сервера.
func openTaskQueue() (*TaskQueue, error) {
	uri := os.Getenv("REDIS_URL")
	if uri == "" {
		return nil, errors.New("REDIS_URL is not configured")
	}

	options, err := redis.ParseURL(uri)
	if err != nil {
		return nil, errors.New("invalid REDIS_URL")
	}

	options.MaxRetries = -1
	options.DialTimeout = taskQueueTimeout
	options.ReadTimeout = taskQueueTimeout
	options.WriteTimeout = taskQueueTimeout
	options.ContextTimeoutEnabled = true

	client := redis.NewClient(options)

	ctx, cancel := context.WithTimeout(
		context.Background(),
		taskQueueTimeout,
	)
	defer cancel()

	if err := client.Ping(ctx).Err(); err != nil {
		client.Close()
		return nil, err
	}

	return &TaskQueue{client: client}, nil
}

// Close освобождает ресурсы подключения.
func (queue *TaskQueue) Close() error {
	return queue.client.Close()
}

// enqueueTaskScript атомарно создаёт задачу
// и помещает её в очередь с заданным приоритетом.
const enqueueTaskScript = `
local status = redis.call("HGET", KEYS[2], "status")

if status then
    return 0
end

redis.call("HSET", KEYS[2],
    "request_id", ARGV[1],
    "priority", ARGV[2],
    "status", "queued",
    "created_at", ARGV[3]
)

redis.call("ZADD", KEYS[1], ARGV[2], ARGV[1])

return 1
`

// enqueueTask добавляет заявку в оперативную очередь.
func (queue *TaskQueue) enqueueTask(
	ctx context.Context,
	requestID int64,
	priority int,
) error {
	if requestID <= 0 {
		return errors.New("request ID must be positive")
	}

	if priority < 1 || priority > 5 {
		return errors.New("priority must be between 1 and 5")
	}

	ctx, cancel := context.WithTimeout(ctx, taskQueueTimeout)
	defer cancel()

	requestIDString := strconv.FormatInt(requestID, 10)
	taskKey := taskKeyPrefix + requestIDString

	result, err := queue.client.Eval(
		ctx,
		enqueueTaskScript,
		[]string{taskQueueKey, taskKey},
		requestIDString,
		priority,
		time.Now().UTC().Format(time.RFC3339),
	).Int()

	if err != nil {
		return err
	}

	if result == 0 {
		return errors.New("task already exists")
	}

	return nil
}

// claimTaskScript атомарно выбирает задачу с наивысшим
// приоритетом и назначает её сотруднику.
const claimTaskScript = `
local tasks = redis.call("ZRANGE", KEYS[1], 0, 0)

if #tasks == 0 then
    return ""
end

local requestID = tasks[1]
local taskKey = ARGV[1] .. requestID

local status = redis.call("HGET", taskKey, "status")

if status ~= "queued" then
    return redis.error_reply("Invalid task status")
end

redis.call("HSET", taskKey,
    "status", "claimed",
    "employee_id", ARGV[2],
    "claimed_at", ARGV[3]
)

redis.call("ZREM", KEYS[1], requestID)

return requestID
`

// claimTask назначает первую доступную задачу сотруднику.
func (queue *TaskQueue) claimTask(
	ctx context.Context,
	employeeID int64,
) (int64, error) {
	if employeeID <= 0 {
		return 0, errors.New("employee ID must be positive")
	}

	ctx, cancel := context.WithTimeout(ctx, taskQueueTimeout)
	defer cancel()

	result, err := queue.client.Eval(
		ctx,
		claimTaskScript,
		[]string{taskQueueKey},
		taskKeyPrefix,
		strconv.FormatInt(employeeID, 10),
		time.Now().UTC().Format(time.RFC3339),
	).Text()

	if err != nil {
		return 0, err
	}

	if result == "" {
		return 0, errors.New("task queue is empty")
	}

	return strconv.ParseInt(result, 10, 64)
}

// getTask возвращает информацию о задаче по ID заявки.
func (queue *TaskQueue) getTask(
	ctx context.Context,
	requestID int64,
) (*Task, error) {
	if requestID <= 0 {
		return nil, errors.New("request ID must be positive")
	}

	ctx, cancel := context.WithTimeout(ctx, taskQueueTimeout)
	defer cancel()

	taskKey := taskKeyPrefix + strconv.FormatInt(requestID, 10)

	fields, err := queue.client.HGetAll(ctx, taskKey).Result()
	if err != nil {
		return nil, err
	}

	if len(fields) == 0 {
		return nil, errors.New("task not found")
	}

	priority, err := strconv.Atoi(fields["priority"])
	if err != nil {
		return nil, err
	}

	var employeeID int64

	if fields["employee_id"] != "" {
		employeeID, err = strconv.ParseInt(
			fields["employee_id"], 10, 64,
		)
		if err != nil {
			return nil, err
		}
	}

	return &Task{
		RequestID:  requestID,
		Priority:   priority,
		Status:     fields["status"],
		EmployeeID: employeeID,
		CreatedAt:  fields["created_at"],
		ClaimedAt:  fields["claimed_at"],
	}, nil
}

// listTasks возвращает ID ожидающих задач
// в порядке их приоритета.
func (queue *TaskQueue) listTasks(
	ctx context.Context,
) ([]int64, error) {
	ctx, cancel := context.WithTimeout(ctx, taskQueueTimeout)
	defer cancel()

	members, err := queue.client.ZRange(
		ctx, taskQueueKey, 0, -1,
	).Result()

	if err != nil {
		return nil, err
	}

	tasks := make([]int64, 0, len(members))

	for _, member := range members {
		requestID, err := strconv.ParseInt(member, 10, 64)
		if err != nil {
			return nil, err
		}

		tasks = append(tasks, requestID)
	}

	return tasks, nil
}

// nextRequestID reads the queue head without removing it before SQL commits.
func (queue *TaskQueue) nextRequestID(ctx context.Context) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, taskQueueTimeout)
	defer cancel()

	members, err := queue.client.ZRange(ctx, taskQueueKey, 0, 0).Result()
	if err != nil || len(members) == 0 {
		return 0, err
	}
	return strconv.ParseInt(members[0], 10, 64)
}

const finishAssignmentScript = `
local status = redis.call("HGET", KEYS[2], "status")
if status ~= "queued" then
    if status == false then
        redis.call("ZREM", KEYS[1], ARGV[1])
    end
    return 0
end
if ARGV[2] == "0" then
    redis.call("DEL", KEYS[2])
else
    redis.call("HSET", KEYS[2], "status", "claimed",
        "employee_id", ARGV[2], "claimed_at", ARGV[3])
end
return redis.call("ZREM", KEYS[1], ARGV[1])
`

// A zero employeeID discards a task for a missing or terminal request.
func (queue *TaskQueue) finishAssignment(ctx context.Context, requestID, employeeID int64) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, taskQueueTimeout)
	defer cancel()

	id := strconv.FormatInt(requestID, 10)
	removed, err := queue.client.Eval(ctx, finishAssignmentScript,
		[]string{taskQueueKey, taskKeyPrefix + id}, id,
		strconv.FormatInt(employeeID, 10), time.Now().UTC().Format(time.RFC3339)).Int()
	return removed == 1, err
}
