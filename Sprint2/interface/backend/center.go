package backend

import (
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/lib/pq"
)

func (api *businessAPI) center(r *http.Request) (any, error) {
	u := current(r)
	return SQLReport(api.pg, r, `WITH visible AS (
 SELECT id FROM request WHERE NOT $1::boolean OR EXISTS(
 SELECT FROM master_assignment a WHERE a.request_id=request.id AND a.is_active AND a.employee_id=$2)
 ), visible_repairs AS (
 SELECT r.*,w.request_id FROM repair r JOIN work w ON w.id=r.work_id JOIN visible v ON v.id=w.request_id
 )
 SELECT json_build_object(
 'requests',(SELECT json_agg(t ORDER BY id DESC) FROM (
 SELECT r.*,CASE WHEN NOT $1 THEN c.full_name END AS client,CASE WHEN NOT $1 THEN coalesce(c.phone,c.email) END AS contact,e.type,e.manufacturer,e.model,
 a.employee_id AS master_id,m.full_name AS master,d.result,d.cost AS diagnostic_cost,CASE WHEN NOT $1 THEN p.status END AS payment
 FROM request r JOIN visible v ON v.id=r.id JOIN equipment e ON e.id=r.equipment_id JOIN client c ON c.id=e.client_id
 LEFT JOIN master_assignment a ON a.request_id=r.id AND a.is_active
 LEFT JOIN employee m ON m.id=a.employee_id LEFT JOIN diagnosis d ON d.request_id=r.id
 LEFT JOIN payment p ON p.request_id=r.id) t),
 'clients',(SELECT json_agg(c ORDER BY full_name) FROM client c WHERE NOT $1),
 'equipment',(SELECT json_agg(e ORDER BY id DESC) FROM equipment e WHERE NOT $1),
 'staff',(SELECT json_agg(e ORDER BY full_name) FROM (
 SELECT e.id,e.full_name,e.specialization,CASE WHEN $3 THEN e.phone END AS phone,
 CASE WHEN $3 THEN a.login END AS login,CASE WHEN $3 THEN a.enabled END AS enabled
 FROM employee e LEFT JOIN center_account a ON a.employee_id=e.id WHERE NOT $1 OR e.id=$2
 ) e),
 'parts',(SELECT json_agg(t ORDER BY name) FROM (SELECT p.*,stock_quantity-coalesce(sum(quantity),0) AS available FROM part p LEFT JOIN part_reservation pr ON pr.part_id=p.id AND pr.status='Активен' GROUP BY p.id)t),
 'assignments',(SELECT json_agg(a ORDER BY id DESC) FROM master_assignment a WHERE NOT $1 OR (a.employee_id=$2 AND a.is_active)),
 'usage',(SELECT json_agg(u) FROM used_part u WHERE $3),
 'works',(SELECT json_agg(w) FROM work w WHERE request_id IN (SELECT id FROM visible)),
 'repairs',(SELECT json_agg(t ORDER BY id) FROM visible_repairs t),
 'reservations',(SELECT json_agg(t) FROM (SELECT pr.*,p.name,p.price FROM part_reservation pr JOIN part p ON p.id=pr.part_id WHERE repair_id IN (SELECT id FROM visible_repairs))t),
 'history',(SELECT json_agg(h ORDER BY id) FROM status_history h WHERE request_id IN (SELECT id FROM visible)),
 'notifications',(SELECT json_agg(n ORDER BY id DESC) FROM notification n WHERE NOT $1),
 'payments',(SELECT json_agg(p ORDER BY id DESC) FROM payment p WHERE NOT $1))`, u.Role == technician, u.Employee, u.Role == manager)
}

type command struct {
	Action, Name, Phone, Type, Manufacturer, Model, Serial, Description, Reason, Method, Cost, Price, Role, Article, Old string
	ID, Master, Operator, Equipment, Client, Part, Repair, Quantity                                                      int64
}

var money = regexp.MustCompile(`^[0-9]{1,10}([.][0-9]{1,2})?$`)

func bad(message string) error { return InvalidInput("action", message) }

func (api *businessAPI) action(r *http.Request) (any, error) {
	var c command
	if err := DecodeAPIBody(r, &c); err != nil {
		return nil, err
	}
	u := current(r)
	if !u.allows(c.Action) {
		return nil, forbidden()
	}
	if u.Role == operator {
		c.Operator = u.Employee
	}
	for _, f := range []*string{&c.Name, &c.Phone, &c.Type, &c.Manufacturer, &c.Model, &c.Description, &c.Reason, &c.Method} {
		*f = strings.TrimSpace(*f)
	}
	tx, err := api.pg.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, Unavailable("postgresql", err)
	}
	defer tx.Rollback()
	if u.Role == technician {
		var locked int64
		if err = tx.QueryRow("SELECT id FROM request WHERE id=$1 FOR UPDATE", c.ID).Scan(&locked); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, forbidden()
			}
			return nil, err
		}
		if err = tx.QueryRow("SELECT employee_id FROM master_assignment WHERE request_id=$1 AND is_active FOR UPDATE", c.ID).Scan(&locked); err != nil || locked != u.Employee {
			return nil, forbidden()
		}
	}
	if err = c.apply(tx); err != nil {
		var db *pq.Error
		if errors.As(err, &db) {
			switch db.Code {
			case "23514":
				if db.Constraint == "" {
					return nil, bad(db.Message)
				}
			case "23505":
				return nil, bad("Такая запись уже существует. Проверьте серийный номер, резерв или оплату.")
			case "22001", "22003":
				return nil, bad("Слишком длинное значение или большая сумма")
			}
		}
		if errors.Is(err, sql.ErrNoRows) {
			return nil, bad("Данные изменились или запись не найдена. Обновите страницу.")
		}
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return map[string]int64{"id": c.ID}, nil
}

func (c *command) apply(tx *sql.Tx) error {
	exec := func(q string, args ...any) error { _, err := tx.Exec(q, args...); return err }
	switch c.Action {
	case "staff":
		if c.Name == "" || (c.Role != "Мастер" && c.Role != "Оператор") {
			return bad("Укажите ФИО и должность")
		}
		return tx.QueryRow("INSERT INTO employee(full_name,specialization,phone) VALUES($1,$2,$3) RETURNING id", c.Name, c.Role, c.Phone).Scan(&c.ID)
	case "part":
		if c.Name == "" || !money.MatchString(c.Price) || c.Quantity < 0 {
			return bad("Проверьте название, цену и количество")
		}
		return tx.QueryRow("INSERT INTO part(name,article,price,stock_quantity) VALUES($1,$2,$3,$4) RETURNING id", c.Name, c.Article, c.Price, c.Quantity).Scan(&c.ID)
	case "create", "client", "equipment":
		if c.Equipment == 0 {
			if c.Client == 0 {
				if c.Name == "" || c.Phone == "" {
					return bad("Укажите ФИО и телефон")
				}
				if err := tx.QueryRow("INSERT INTO client(full_name,phone) VALUES($1,$2) RETURNING id", c.Name, c.Phone).Scan(&c.Client); err != nil {
					return err
				}
				if c.Action == "client" {
					c.ID = c.Client
					return nil
				}
			}
			if c.Type == "" || c.Manufacturer == "" || c.Model == "" {
				return bad("Заполните данные техники")
			}
			if err := tx.QueryRow(`INSERT INTO equipment(client_id,type,manufacturer,model,serial_number,status) VALUES($1,$2,$3,$4,nullif($5,''),'Зарегистрировано') RETURNING id`, c.Client, c.Type, c.Manufacturer, c.Model, c.Serial).Scan(&c.Equipment); err != nil {
				return err
			}
			if c.Action == "equipment" {
				c.ID = c.Equipment
				return nil
			}
		}
		if c.Description == "" {
			return bad("Опишите неисправность")
		}
		if err := tx.QueryRow(`INSERT INTO request(equipment_id,description,operator_id)
 SELECT id,$2,nullif($3::bigint,0) FROM equipment WHERE id=$1 AND ($3=0 OR EXISTS(SELECT FROM employee WHERE id=$3 AND specialization='Оператор')) RETURNING id`, c.Equipment, c.Description, c.Operator).Scan(&c.ID); err != nil {
			return err
		}
		return exec("INSERT INTO status_history(request_id,new_status) VALUES($1,'Создана')", c.ID)
	}
	var status string
	var master, equipment int64
	if err := tx.QueryRow(`SELECT status,equipment_id FROM request WHERE id=$1 FOR UPDATE`, c.ID).Scan(&status, &equipment); err != nil {
		return err
	}
	if status != c.Old || status == "Закрыта" || status == "Отменена" {
		return bad("Заявка закрыта или статус изменился. Обновите список.")
	}
	// Read the assignment after acquiring the same request lock as queue/claim.
	if err := tx.QueryRow("SELECT coalesce((SELECT employee_id FROM master_assignment WHERE request_id=$1 AND is_active),0)", c.ID).Scan(&master); err != nil {
		return err
	}
	required := map[string]string{"accept": "Создана", "start": "Принята", "diagnose": "На диагностике", "approve": "Ожидание", "revise": "В ремонте", "ready": "В ремонте", "close": "Готова"}
	if from, ok := required[c.Action]; ok && status != from {
		return bad("Действие недоступно на текущем этапе")
	}
	var next, device string
	switch c.Action {
	case "edit":
		if c.Description == "" {
			return bad("Опишите неисправность")
		}
		return exec("UPDATE request SET description=$2 WHERE id=$1", c.ID, c.Description)
	case "accept":
		next, device = "Принята", "Принято в сервис"
		if err := exec("UPDATE request SET received_at=now() WHERE id=$1", c.ID); err != nil {
			return err
		}
	case "assign":
		if c.Master == master {
			return bad("Выберите другого мастера")
		}
		if err := exec("UPDATE master_assignment SET is_active=false,ended_at=now() WHERE request_id=$1 AND is_active", c.ID); err != nil {
			return err
		}
		return tx.QueryRow(`INSERT INTO master_assignment(request_id,employee_id) SELECT $1,id FROM employee WHERE id=$2 AND specialization='Мастер' RETURNING employee_id`, c.ID, c.Master).Scan(&master)
	case "start":
		next, device = "На диагностике", "На диагностике"
	case "diagnose":
		if c.Description == "" || !money.MatchString(c.Cost) || !money.MatchString(c.Price) || master == 0 {
			return bad("Проверьте мастера, заключение и суммы")
		}
		if err := exec(`INSERT INTO diagnosis(request_id,master_id,result,cost) VALUES($1,$2,$3,$4)
 ON CONFLICT(request_id) DO UPDATE SET result=excluded.result,cost=excluded.cost,master_id=excluded.master_id`, c.ID, master, c.Description, c.Cost); err != nil {
			return err
		}
		if err := exec(`INSERT INTO work(request_id,cost) SELECT $1::bigint,$2 WHERE NOT EXISTS(SELECT FROM work WHERE request_id=$1)`, c.ID, c.Price); err != nil {
			return err
		}
		if err := exec("UPDATE work SET cost=$2 WHERE request_id=$1 AND status='Запланирована'", c.ID, c.Price); err != nil {
			return err
		}
		next = "Ожидание"
		if err := exec(`UPDATE request SET status='Ожидание',waiting_reason=$2,preliminary_cost=$3::numeric+$4::numeric WHERE id=$1`, c.ID, c.Reason, c.Cost, c.Price); err != nil {
			return err
		}
	case "approve":
		if c.Method == "" {
			return bad("Укажите способ согласования")
		}
		next, device = "В ремонте", "На ремонте"
		if err := exec(`UPDATE request SET status='В ремонте',waiting_reason=NULL,client_approved=true,approval_at=now(),approval_method=$2 WHERE id=$1`, c.ID, c.Method); err != nil {
			return err
		}
		if err := exec("UPDATE work SET status='Выполняется',started_at=now() WHERE request_id=$1 AND status='Запланирована'", c.ID); err != nil {
			return err
		}
	case "revise":
		if !money.MatchString(c.Price) {
			return bad("Укажите новую стоимость работы")
		}
		next = "Ожидание"
		if err := exec("UPDATE work SET cost=$2 WHERE request_id=$1 AND status='Выполняется'", c.ID, c.Price); err != nil {
			return err
		}
		if err := exec(`UPDATE request SET status='Ожидание',waiting_reason='CLIENT_APPROVAL',preliminary_cost=$2::numeric+(SELECT cost FROM diagnosis WHERE request_id=$1) WHERE id=$1`, c.ID, c.Price); err != nil {
			return err
		}
	case "repair":
		if status != "В ремонте" || c.Description == "" || master == 0 || !money.MatchString(c.Cost) {
			return bad("Проверьте ремонт и назначение мастера")
		}
		return tx.QueryRow(`INSERT INTO repair(work_id,master_id,description,cost,status,started_at) SELECT id,$2,$3,$4,'Выполняется',now() FROM work WHERE request_id=$1 AND status='Выполняется' ORDER BY id LIMIT 1 RETURNING id`, c.ID, master, c.Description, c.Cost).Scan(&c.Repair)
	case "reserve", "release", "finish", "discard":
		if status != "В ремонте" {
			return bad("Сначала начните ремонт")
		}
		if err := tx.QueryRow(`SELECT r.id FROM repair r JOIN work w ON w.id=r.work_id WHERE r.id=$1 AND w.request_id=$2 AND r.status IN ('Запланирован','Выполняется','Приостановлен') FOR UPDATE`, c.Repair, c.ID).Scan(&c.Repair); err != nil {
			return err
		}
		if c.Action == "release" {
			return tx.QueryRow("UPDATE part_reservation SET status='Отменён' WHERE repair_id=$1 AND part_id=$2 AND status='Активен' RETURNING part_id", c.Repair, c.Part).Scan(&c.Part)
		}
		if c.Action == "reserve" {
			if c.Quantity < 1 {
				return bad("Укажите количество")
			}
			return exec("INSERT INTO part_reservation(repair_id,part_id,quantity) VALUES($1,$2,$3)", c.Repair, c.Part, c.Quantity)
		}
		if c.Action == "discard" {
			if err := exec("UPDATE part_reservation SET status='Отменён' WHERE repair_id=$1 AND status='Активен'", c.Repair); err != nil {
				return err
			}
			return exec("UPDATE repair SET status='Отменён',ended_at=now() WHERE id=$1", c.Repair)
		}
		if c.Description == "" {
			return bad("Укажите результат")
		}
		if err := exec("UPDATE repair SET status='Завершён',ended_at=now(),result=$2 WHERE id=$1", c.Repair, c.Description); err != nil {
			return err
		}
		return exec(`WITH used AS (UPDATE part_reservation SET status='Использован' WHERE repair_id=$1 AND status='Активен' RETURNING *),
 items AS (INSERT INTO used_part(repair_id,part_id,quantity) SELECT repair_id,part_id,quantity FROM used RETURNING *)
 UPDATE part SET stock_quantity=stock_quantity-items.quantity FROM items WHERE part.id=items.part_id`, c.Repair)
	case "ready":
		next, device = "Готова", "Готово к выдаче"
		if err := exec("UPDATE work SET status='Завершена',ended_at=now() WHERE request_id=$1 AND status='Выполняется'", c.ID); err != nil {
			return err
		}
		if err := exec(`UPDATE request SET completed_at=now(),total_cost=
 coalesce((SELECT cost FROM diagnosis WHERE request_id=$1),0)+
 coalesce((SELECT sum(cost) FROM work WHERE request_id=$1 AND status='Завершена'),0)+
 coalesce((SELECT sum(quantity*unit_price) FROM used_part u JOIN repair r ON r.id=u.repair_id JOIN work w ON w.id=r.work_id WHERE w.request_id=$1),0)
 WHERE id=$1`, c.ID); err != nil {
			return err
		}
	case "close":
		next, device = "Закрыта", "Выдано"
		if c.Method == "" {
			return bad("Выберите способ оплаты")
		}
		if err := exec(`INSERT INTO payment(request_id,amount,paid_at,method,status)
 SELECT id,total_cost,CASE WHEN total_cost>0 THEN now() END,$2,CASE WHEN total_cost>0 THEN 'Оплачено' ELSE 'Не требуется' END FROM request WHERE id=$1 ON CONFLICT(request_id) DO NOTHING`, c.ID, c.Method); err != nil {
			return err
		}
		if err := exec("UPDATE request SET issued_at=now() WHERE id=$1", c.ID); err != nil {
			return err
		}
	case "cancel":
		next, device = "Отменена", "Выдано"
		if c.Reason == "" {
			return bad("Укажите причину отмены")
		}
		if err := exec(`UPDATE request SET status_change_reason=$2,operator_id=coalesce((SELECT id FROM employee WHERE id=$3 AND specialization='Оператор'),operator_id) WHERE id=$1`, c.ID, c.Reason, c.Operator); err != nil {
			return err
		}
		if err := exec(`UPDATE part_reservation SET status='Отменён' WHERE status='Активен' AND repair_id IN (SELECT r.id FROM repair r JOIN work w ON w.id=r.work_id WHERE w.request_id=$1)`, c.ID); err != nil {
			return err
		}
		if err := exec(`UPDATE repair SET status='Отменён',ended_at=now() WHERE status NOT IN ('Завершён','Отменён') AND work_id IN (SELECT id FROM work WHERE request_id=$1)`, c.ID); err != nil {
			return err
		}
		if err := exec("UPDATE work SET status='Отменена',ended_at=now() WHERE request_id=$1 AND status NOT IN ('Завершена','Отменена')", c.ID); err != nil {
			return err
		}
	default:
		return bad("Неизвестное действие")
	}

	if next != "Ожидание" && next != "В ремонте" {
		if err := exec("UPDATE request SET status=$2,waiting_reason=NULL WHERE id=$1", c.ID, next); err != nil {
			return err
		}
	}
	if device != "" {
		if err := exec("UPDATE equipment SET status=$2 WHERE id=$1", equipment, device); err != nil {
			return err
		}
	}
	if next == "Закрыта" || next == "Отменена" {
		if err := exec("UPDATE master_assignment SET ended_at=now(),is_active=false WHERE request_id=$1 AND is_active", c.ID); err != nil {
			return err
		}
	}
	return exec("INSERT INTO notification(request_id,event_type) VALUES($1,$2)", c.ID, next)
}
