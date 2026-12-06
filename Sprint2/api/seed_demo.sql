-- Добавляет новый учебный набор. Существующие строки не меняет.
-- Одна SQL-команда: весь набор создаётся атомарно.
WITH new_client AS (
 INSERT INTO client(full_name, phone) VALUES ('API Demo Client', '+70000000000') RETURNING id
), new_master AS (
 INSERT INTO employee(full_name, specialization) VALUES ('API Demo Master', 'Мастер') RETURNING id
), new_equipment AS (
 INSERT INTO equipment(client_id, type, manufacturer, model, status)
 SELECT id, 'Ноутбук', 'Demo', 'API Model', 'Принято в сервис' FROM new_client RETURNING id
), new_request AS (
 INSERT INTO request(equipment_id, description, status, received_at)
 SELECT id, 'Учебная заявка HTTP API', 'Принята', now() FROM new_equipment RETURNING id
), new_work AS (
 INSERT INTO work(request_id, status, cost)
 SELECT id, 'Выполняется', 100.00 FROM new_request RETURNING id
), new_repair AS (
 INSERT INTO repair(work_id, master_id, description, cost, result, status)
 SELECT w.id, m.id, 'Учебный ремонт', 100.00, 'Проверено', 'Завершён'
 FROM new_work w CROSS JOIN new_master m RETURNING id
), new_diagnosis AS (
 INSERT INTO diagnosis(request_id, master_id, result)
 SELECT r.id, m.id, 'Учебная диагностика' FROM new_request r CROSS JOIN new_master m RETURNING id
), new_payment AS (
 INSERT INTO payment(request_id, amount, paid_at, method, status)
 SELECT id, 100.00, TIMESTAMP '2026-10-15 12:00:00', 'Карта', 'Оплачено' FROM new_request RETURNING id
), new_part AS (
 INSERT INTO part(name, price, stock_quantity) VALUES ('API Demo Part', 100.00, 5) RETURNING id
)
SELECT json_build_object('request_id', r.id, 'employee_id', m.id, 'diagnosis_id', d.id, 'part_id', p.id)
FROM new_request r CROSS JOIN new_master m CROSS JOIN new_diagnosis d CROSS JOIN new_part p;
