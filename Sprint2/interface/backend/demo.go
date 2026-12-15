package backend

import (
	"context"
	"database/sql"
	"fmt"
	"os"
)

// SeedDemo is only called by the local demo container. Use the same commands
// and lifecycle checks as the UI, committing the entire PostgreSQL set once.
func SeedDemo(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("LOCK TABLE center_account IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		return err
	}
	var populated bool
	if err = tx.QueryRow("SELECT EXISTS(SELECT FROM center_account) OR EXISTS(SELECT FROM request)").Scan(&populated); err != nil {
		return err
	}
	if populated {
		return nil
	}
	op := command{Action: "staff", Name: "Мария Котова", Role: operator}
	tech := command{Action: "staff", Name: "Илья Попов", Role: technician}
	for _, person := range []*command{&op, &tech} {
		if err = person.apply(tx); err != nil {
			return err
		}
	}
	for _, a := range []struct {
		login, env string
		id         int64
	}{
		{"manager", "DEMO_MANAGER_PASSWORD", 0}, {"operator", "DEMO_OPERATOR_PASSWORD", op.ID}, {"master", "DEMO_MASTER_PASSWORD", tech.ID},
	} {
		hash, err := hashPassword(a.login, os.Getenv(a.env))
		if err != nil {
			return fmt.Errorf("check %s: %w", a.env, err)
		}
		if _, err = tx.Exec("INSERT INTO center_account(login,password_hash,employee_id) VALUES($1,$2,nullif($3::bigint,0))", a.login, hash, a.id); err != nil {
			return err
		}
	}
	devices := []struct{ kind, brand, model, fault, part string }{
		{"Ноутбук", "ASUS", "ZenBook 14", "Перегрев", "Вентилятор"},
		{"Планшет", "Apple", "iPad Air", "Не заряжается", "Аккумулятор"},
		{"Смартфон", "Samsung", "Galaxy S23", "Повреждён экран", "Дисплей"},
		{"Принтер", "HP", "LaserJet Pro", "Не подаёт бумагу", "Ролик подачи"},
	}
	parts := make([]int64, len(devices))
	for i, d := range devices {
		p := command{Action: "part", Name: d.part, Article: "DEMO-" + d.model, Price: fmt.Sprint(650 + i*250), Quantity: 25}
		if err = p.apply(tx); err != nil {
			return err
		}
		parts[i] = p.ID
	}
	names := []string{"Дарья Белова", "Никита Волков", "Антон Павлов", "Ирина Иванова", "Денис Климов", "Вера Петрова", "Софья Лебедева", "Максим Власов"}
	clients := make([]int64, len(names))
	n := 0
	for day, count := range []int{3, 5, 4, 6, 2, 4, 5, 3, 7, 5, 3, 6, 4, 3} {
		for j := 0; j < count; j++ {
			i := n % len(names)
			k := (n + day) % len(devices)
			d := devices[k]
			req := command{Action: "create", Operator: op.ID, Client: clients[i], Name: names[i], Phone: fmt.Sprintf("+7 000 000-00-%02d", i+1), Type: d.kind, Manufacturer: d.brand, Model: d.model, Description: d.fault, Serial: fmt.Sprintf("DEMO-%03d", n+1)}
			if err = req.apply(tx); err != nil {
				return err
			}
			clients[i] = req.Client
			if _, err = tx.Exec("UPDATE request SET created_at=now()-$2::int*interval '1 day' WHERE id=$1", req.ID, 13-day); err != nil {
				return err
			}
			price := fmt.Sprint(900 + 350*(n%6))
			steps := []command{
				{Action: "accept", Old: "Создана"},
				{Action: "assign", Old: "Принята", Master: tech.ID},
				{Action: "start", Old: "Принята"},
				{Action: "diagnose", Old: "На диагностике", Cost: "500", Price: price, Description: "Требуется замена детали — " + d.part, Reason: "CLIENT_APPROVAL"},
				{Action: "approve", Old: "Ожидание", Method: "Лично"},
				{Action: "repair", Old: "В ремонте", Cost: price, Description: "Замена детали — " + d.part},
				{Action: "reserve", Old: "В ремонте", Part: parts[k], Quantity: 1},
				{Action: "finish", Old: "В ремонте", Description: "Проверено"},
				{Action: "ready", Old: "В ремонте"},
				{Action: "close", Old: "Готова", Method: "Карта"},
			}
			limit := []int{0, 2, 3, 4, 5, 7, 9, 10, 10, 7, 4}[n%11]
			for ix := 0; ix < limit; ix++ {
				step := &steps[ix]
				step.ID = req.ID
				if ix > 5 {
					step.Repair = steps[5].Repair
				}
				if err = step.apply(tx); err != nil {
					return fmt.Errorf("demo request %d, %s: %w", req.ID, step.Action, err)
				}
			}
			n++
		}
	}
	return tx.Commit()
}
