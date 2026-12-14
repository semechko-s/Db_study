package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

func (api *businessAPI) enqueue(r *http.Request) (any, error) {
	var input struct {
		RequestID int64 `json:"request_id"`
		Priority  int   `json:"priority"`
	}
	if err := decodeAPIBody(r, &input); err != nil {
		return nil, err
	}
	if input.RequestID <= 0 {
		return nil, invalidInput("request_id", "Нужен положительный целый ID заявки")
	}
	if input.Priority < 1 || input.Priority > 5 {
		return nil, invalidInput("priority", "Нужно целое число от 1 до 5; 1 — высший приоритет")
	}
	var status string
	err := api.pg.QueryRowContext(r.Context(), "SELECT status FROM request WHERE id=$1", input.RequestID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, &apiError{Status: 404, Code: "request_not_found", Message: "Заявка не найдена"}
	}
	if err != nil {
		return nil, unavailable("postgresql", err)
	}
	if status == "Закрыта" || status == "Отменена" {
		return nil, &apiError{Status: 409, Code: "request_inactive", Message: "Закрытую или отменённую заявку нельзя поставить в очередь"}
	}
	queue, err := openTaskQueue()
	if err != nil {
		return nil, unavailable("redis", err)
	}
	defer queue.Close()
	if err := queue.enqueueTask(r.Context(), input.RequestID, input.Priority); err != nil {
		if err.Error() == "task already exists" {
			return nil, &apiError{Status: 409, Code: "task_exists", Message: "Задача уже добавлена"}
		}
		return nil, unavailable("redis", err)
	}
	// Не делаем дополнительное чтение после записи: его ошибка не отменяет успех.
	return map[string]any{"request_id": input.RequestID, "priority": input.Priority, "status": taskStatusQueued}, nil
}

func (api *businessAPI) claim(r *http.Request) (any, error) {
	var input struct {
		EmployeeID int64 `json:"employee_id"`
	}
	if err := decodeAPIBody(r, &input); err != nil {
		return nil, err
	}
	if input.EmployeeID <= 0 {
		return nil, invalidInput("employee_id", "Нужен положительный целый ID сотрудника")
	}
	var master bool
	err := api.pg.QueryRowContext(r.Context(), "SELECT COALESCE(specialization='Мастер', false) FROM employee WHERE id=$1", input.EmployeeID).Scan(&master)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, &apiError{Status: 404, Code: "employee_not_found", Message: "Сотрудник не найден"}
	}
	if err != nil {
		return nil, unavailable("postgresql", err)
	}
	if !master {
		return nil, &apiError{Status: 409, Code: "employee_not_master", Message: "Задачу может взять только сотрудник со специализацией Мастер"}
	}
	queue, err := openTaskQueue()
	if err != nil {
		return nil, unavailable("redis", err)
	}
	defer queue.Close()
	for {
		requestID, err := queue.nextRequestID(r.Context())
		if err != nil {
			return nil, unavailable("redis", err)
		}
		if requestID == 0 {
			return nil, &apiError{Status: 409, Code: "queue_empty", Message: "Нет доступных задач"}
		}

		assignedEmployee, created, err := api.persistAssignment(r.Context(), requestID, input.EmployeeID)
		if err != nil {
			return nil, unavailable("postgresql", err)
		}
		updated, err := queue.finishAssignment(r.Context(), requestID, assignedEmployee)
		if err != nil {
			return nil, unavailable("redis", err)
		}
		if (created || updated) && assignedEmployee == input.EmployeeID {
			return map[string]any{"request_id": requestID, "employee_id": assignedEmployee, "status": taskStatusClaimed}, nil
		}
	}
}

// Lock the request before reading the active assignment. Retrying after a Redis
// failure reuses the SQL assignment instead of creating or replacing it.
func (api *businessAPI) persistAssignment(ctx context.Context, requestID, employeeID int64) (int64, bool, error) {
	tx, err := api.pg.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()

	var status string
	err = tx.QueryRowContext(ctx, "SELECT status FROM request WHERE id=$1 FOR UPDATE", requestID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) || status == "Закрыта" || status == "Отменена" {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}

	// The partial unique index also protects against a concurrent SQL writer
	// that does not acquire the request lock before assigning a master.
	result, err := tx.ExecContext(ctx, `
		INSERT INTO master_assignment(request_id, employee_id) VALUES ($1, $2)
		ON CONFLICT (request_id) WHERE is_active DO NOTHING`, requestID, employeeID)
	if err != nil {
		return 0, false, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return 0, false, err
	}
	var assignedEmployee int64
	if err := tx.QueryRowContext(ctx, `
		SELECT employee_id FROM master_assignment WHERE request_id=$1 AND is_active FOR SHARE`,
		requestID).Scan(&assignedEmployee); err != nil {
		return 0, false, err
	}
	if err := tx.Commit(); err != nil {
		return 0, false, err
	}
	return assignedEmployee, count == 1, nil
}

func (api *businessAPI) compatibility(r *http.Request) (any, error) {
	load := func() ([]compatibilityRow, error) { return loadCompatibilityReport(r.Context(), api.mongo, false) }
	var rows []compatibilityRow
	var err error
	if api.cache == nil {
		rows, err = load()
	} else {
		rows, err = cachedCompatibilityReport(r.Context(), api.cache, load)
	}
	if err != nil {
		return nil, unavailable("mongodb", err)
	}
	return map[string]any{"data": rows}, nil
}

// PostgreSQL сам собирает строки отчёта в JSON. Суммы остаются строками NUMERIC.
func (api *businessAPI) sqlReport(r *http.Request, query string, args ...any) (json.RawMessage, error) {
	var data json.RawMessage
	if err := api.pg.QueryRowContext(r.Context(), query, args...).Scan(&data); err != nil {
		return nil, unavailable("postgresql", err)
	}
	return data, nil
}

func paymentPeriod(r *http.Request) (time.Time, time.Time, error) {
	from, err := time.Parse("2006-01-02", r.URL.Query().Get("from"))
	if err != nil || from.Year() < 1 {
		return time.Time{}, time.Time{}, invalidInput("from", "Обязательная дата YYYY-MM-DD")
	}
	to, err := time.Parse("2006-01-02", r.URL.Query().Get("to"))
	if err != nil || to.Year() < 1 {
		return time.Time{}, time.Time{}, invalidInput("to", "Обязательная дата YYYY-MM-DD, верхняя граница не включается")
	}
	if !to.After(from) || to.Sub(from) > 366*24*time.Hour {
		return time.Time{}, time.Time{}, invalidInput("to", "Дата должна быть позже from; период не больше 366 дней")
	}
	return from, to, nil
}

func (api *businessAPI) payments(r *http.Request) (any, error) {
	from, to, err := paymentPeriod(r)
	if err != nil {
		return nil, err
	}
	data, err := api.sqlReport(r, `
		WITH monthly AS (
		 SELECT date_trunc('month', paid_at)::date AS month,
		        COUNT(*) AS payment_count, SUM(amount) AS revenue
		 FROM payment
		 WHERE status='Оплачено' AND paid_at >= $1::date AND paid_at < $2::date
		 GROUP BY 1
		), result AS (
		 SELECT to_char(month, 'YYYY-MM-DD') AS month, payment_count, revenue::text,
		        (LAG(revenue) OVER (ORDER BY month))::text AS previous_month_revenue,
		        (SUM(revenue) OVER (ORDER BY month))::text AS cumulative_revenue
		 FROM monthly
		)
		SELECT COALESCE(json_agg(result ORDER BY month), '[]') FROM result`,
		from.Format("2006-01-02"), to.Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	return map[string]any{"data": data}, nil
}

type queuePriority struct {
	Priority int   `json:"priority"`
	Pending  int64 `json:"pending"`
}

func (api *businessAPI) queueLoad(r *http.Request) (any, error) {
	queue, err := openTaskQueue()
	if err != nil {
		return nil, unavailable("redis", err)
	}
	defer queue.Close()
	// Один ответ Redis даёт согласованный снимок ZSET ожидающих задач.
	members, err := queue.client.ZRangeWithScores(r.Context(), taskQueueKey, 0, -1).Result()
	if err != nil {
		return nil, unavailable("redis", err)
	}
	priorities := make([]queuePriority, 5)
	for i := range priorities {
		priorities[i].Priority = i + 1
	}
	for _, member := range members {
		priority := int(member.Score)
		if priority < 1 || priority > 5 || member.Score != float64(priority) {
			return nil, &apiError{Status: 500, Code: "queue_inconsistent", Message: "Некорректный приоритет в очереди"}
		}
		priorities[priority-1].Pending++
	}
	return map[string]any{"pending_total": len(members), "by_priority": priorities}, nil
}

type repairProgressRow struct {
	RequestID        int64  `json:"request_id"`
	Status           string `json:"status"`
	WorkCount        int64  `json:"work_count"`
	RepairCount      int64  `json:"repair_count"`
	CompletedRepairs int64  `json:"completed_repairs"`
	ReportCount      int64  `json:"diagnostic_report_count"`
	EventCount       int64  `json:"event_count"`
}

func (api *businessAPI) repairProgress(r *http.Request) (any, error) {
	limit := 20
	if raw, exists := r.URL.Query()["limit"]; exists {
		var err error
		limit, err = strconv.Atoi(raw[0])
		if err != nil || limit < 1 || limit > 100 {
			return nil, invalidInput("limit", "Нужно целое число от 1 до 100")
		}
	}
	data, err := api.sqlReport(r, `
		WITH recent AS (SELECT id, status FROM request ORDER BY id DESC LIMIT $1), result AS (
		 SELECT r.id AS request_id, r.status, COUNT(DISTINCT w.id) AS work_count,
		        COUNT(rp.id) AS repair_count,
		        COUNT(rp.id) FILTER (WHERE rp.status='Завершён') AS completed_repairs
		 FROM recent r LEFT JOIN work w ON w.request_id=r.id
		 LEFT JOIN repair rp ON rp.work_id=w.id GROUP BY r.id, r.status
		)
		SELECT COALESCE(json_agg(result ORDER BY request_id DESC), '[]') FROM result`, limit)
	if err != nil {
		return nil, err
	}
	result := make([]repairProgressRow, 0)
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	ids := make([]int64, 0)
	byID := make(map[int64]*repairProgressRow)
	for i, row := range result {
		ids = append(ids, row.RequestID)
		byID[row.RequestID] = &result[i]
	}
	if len(ids) == 0 {
		return map[string]any{"data": result}, nil
	}
	// Группировка по выбранным заявкам: два пакетных запроса вместо N запросов.
	for _, collection := range []string{"diagnostic_reports", "request_events"} {
		cursor, err := api.mongo.Collection(collection).Aggregate(r.Context(), mongo.Pipeline{
			{{Key: "$match", Value: bson.M{"pg_request_id": bson.M{"$in": ids}}}},
			{{Key: "$group", Value: bson.M{"_id": "$pg_request_id", "count": bson.M{"$sum": 1}}}},
		})
		if err != nil {
			return nil, unavailable("mongodb", err)
		}
		var counts []struct {
			ID    int64 `bson:"_id"`
			Count int64 `bson:"count"`
		}
		if err := cursor.All(r.Context(), &counts); err != nil {
			return nil, unavailable("mongodb", err)
		}
		for _, count := range counts {
			if collection == "diagnostic_reports" {
				byID[count.ID].ReportCount = count.Count
			} else {
				byID[count.ID].EventCount = count.Count
			}
		}
	}
	return map[string]any{"data": result}, nil
}
