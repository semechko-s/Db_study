package main

import (
	"context"
	"os"
	"reflect"
	"sync"
	"testing"
)

func TestTaskQueue(t *testing.T) {
	if os.Getenv("REDIS_URL") == "" {
		t.Skip("REDIS_URL is not configured")
	}

	ctx := context.Background()

	queue, err := openTaskQueue()
	if err != nil {
		t.Fatal(err)
	}
	defer queue.Close()

	// Используем отдельные идентификаторы для тестирования.
	const firstID int64 = 900001
	const secondID int64 = 900002
	const employeeID int64 = 101

	// Удаляем только данные тестовых заявок.
	cleanup := func() {
		queue.client.ZRem(
			ctx, taskQueueKey, "900001", "900002",
		)
		queue.client.Del(
			ctx,
			taskKeyPrefix+"900001",
			taskKeyPrefix+"900002",
		)
	}

	cleanup()
	defer cleanup()

	// Проверяем, что очередь не содержит чужих задач.
	tasks, err := queue.listTasks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 0 {
		t.Fatal("test requires an empty queue")
	}

	// Добавляем две задачи с разными приоритетами.
	if err := queue.enqueueTask(ctx, firstID, 3); err != nil {
		t.Fatal(err)
	}

	if err := queue.enqueueTask(ctx, secondID, 1); err != nil {
		t.Fatal(err)
	}

	t.Log("PASS: tasks enqueued")

	// Проверяем порядок задач.
	tasks, err = queue.listTasks(ctx)
	if err != nil {
		t.Fatal(err)
	}

	expected := []int64{secondID, firstID}

	if !reflect.DeepEqual(tasks, expected) {
		t.Fatalf("unexpected queue order: %v", tasks)
	}

	t.Log("PASS: priority ordering")

	// Проверяем защиту от повторного добавления.
	if err := queue.enqueueTask(ctx, firstID, 2); err == nil {
		t.Fatal("duplicate task was accepted")
	}

	t.Log("PASS: duplicate rejected")

	// Получаем задачу с наивысшим приоритетом.
	claimedID, err := queue.claimTask(ctx, employeeID)
	if err != nil {
		t.Fatal(err)
	}

	if claimedID != secondID {
		t.Fatalf("unexpected claimed task: %d", claimedID)
	}

	t.Log("PASS: highest priority task claimed")

	// Проверяем статус и назначенного сотрудника.
	task, err := queue.getTask(ctx, claimedID)
	if err != nil {
		t.Fatal(err)
	}

	if task.Status != taskStatusClaimed ||
		task.EmployeeID != employeeID {
		t.Fatalf("unexpected task state: %+v", task)
	}

	t.Log("PASS: task status and employee updated")

	// Проверяем оставшиеся задачи.
	tasks, err = queue.listTasks(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(tasks, []int64{firstID}) {
		t.Fatalf("unexpected remaining tasks: %v", tasks)
	}

	t.Log("PASS: claimed task removed from queue")

	// Получаем последнюю задачу.
	if _, err := queue.claimTask(ctx, employeeID); err != nil {
		t.Fatal(err)
	}

	// Проверяем обработку пустой очереди.
	if _, err := queue.claimTask(ctx, employeeID); err == nil {
		t.Fatal("empty queue did not return an error")
	}

	t.Log("PASS: empty queue handled")
}

func TestTaskQueueConcurrentClaim(t *testing.T) {
	if os.Getenv("REDIS_URL") == "" {
		t.Skip("REDIS_URL is not configured")
	}

	ctx := context.Background()

	queue, err := openTaskQueue()
	if err != nil {
		t.Fatal(err)
	}
	defer queue.Close()

	const requestID int64 = 900003
	const workers = 20

	cleanup := func() {
		queue.client.ZRem(ctx, taskQueueKey, "900003")
		queue.client.Del(ctx, taskKeyPrefix+"900003")
	}

	cleanup()
	defer cleanup()

	tasks, err := queue.listTasks(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if len(tasks) != 0 {
		t.Fatal("test requires an empty queue")
	}

	if err := queue.enqueueTask(ctx, requestID, 1); err != nil {
		t.Fatal(err)
	}

	type claimResult struct {
		employeeID int64
		requestID  int64
		err        error
	}

	results := make(chan claimResult, workers)
	start := make(chan struct{})

	var wg sync.WaitGroup

	// Создаём сотрудников, ожидающих общего сигнала.
	for i := 1; i <= workers; i++ {
		wg.Add(1)

		go func(employeeID int64) {
			defer wg.Done()

			<-start

			id, err := queue.claimTask(ctx, employeeID)

			results <- claimResult{
				employeeID: employeeID,
				requestID:  id,
				err:        err,
			}
		}(int64(i))
	}

	// Одновременно разрешаем всем сотрудникам начать работу.
	close(start)

	wg.Wait()
	close(results)

	successCount := 0
	emptyCount := 0
	var winnerID int64

	for result := range results {
		if result.err != nil {
			if result.err.Error() != "task queue is empty" {
				t.Fatalf("unexpected error: %v", result.err)
			}

			emptyCount++
			continue
		}

		if result.requestID != requestID {
			t.Fatalf("unexpected request ID: %d", result.requestID)
		}

		successCount++
		winnerID = result.employeeID
	}

	t.Logf("Workers: %d", workers)
	t.Logf("Successful claims: %d", successCount)
	t.Logf("Empty queue responses: %d", emptyCount)
	t.Logf("Winner employee ID: %d", winnerID)

	if successCount != 1 {
		t.Fatalf("expected one successful claim, got %d", successCount)
	}

	if emptyCount != workers-1 {
		t.Fatalf("unexpected empty queue count: %d", emptyCount)
	}

	task, err := queue.getTask(ctx, requestID)
	if err != nil {
		t.Fatal(err)
	}

	if task.Status != taskStatusClaimed ||
		task.EmployeeID != winnerID {
		t.Fatalf("unexpected task state: %+v", task)
	}

	tasks, err = queue.listTasks(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if len(tasks) != 0 {
		t.Fatal("queue is not empty")
	}

	t.Log("PASS: atomic claim verified")
}
