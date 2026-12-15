-- Проверка на базе с актуальными миграциями. Все строки теста откатываются.
\set ON_ERROR_STOP on
BEGIN;
DO $$
<<request_lifecycle_checks>>
DECLARE
    client_id bigint;
    equipment_id bigint;
    master_id bigint;
    request_id bigint;
    work_id bigint;
BEGIN
    INSERT INTO client(full_name, phone) VALUES ('Lifecycle test', '100') RETURNING id INTO client_id;
    INSERT INTO equipment(client_id, type, manufacturer, model, status)
    VALUES (client_id, 'Test', 'Test', 'Test', 'Зарегистрировано') RETURNING id INTO equipment_id;
    INSERT INTO employee(full_name, specialization) VALUES ('Lifecycle master', 'Мастер') RETURNING id INTO master_id;
    INSERT INTO request(equipment_id, description) VALUES (equipment_id, 'Lifecycle check') RETURNING id INTO request_id;

    BEGIN
        UPDATE request SET status = 'Готова', client_approved = true, approval_at = now() WHERE id = request_id;
        RAISE EXCEPTION 'Обход цепочки статусов принят';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
    BEGIN
        UPDATE request SET status = 'Принята' WHERE id = request_id;
        RAISE EXCEPTION 'Приём без отметки принят';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
    UPDATE request SET status = 'Принята', received_at = now() WHERE id = request_id;
    INSERT INTO master_assignment(request_id, employee_id) VALUES (request_id, master_id);
    UPDATE request SET status = 'На диагностике' WHERE id = request_id;
    BEGIN
        UPDATE request SET status = 'Ожидание', waiting_reason = 'CLIENT_APPROVAL' WHERE id = request_id;
        RAISE EXCEPTION 'Ожидание без диагностики принято';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
    INSERT INTO diagnosis(request_id, master_id, result, cost) VALUES (request_id, master_id, 'Результат', 50);
    INSERT INTO work(request_id, status, cost) VALUES (request_id, 'Завершена', 100) RETURNING id INTO work_id;
    UPDATE request SET status = 'Ожидание', waiting_reason = 'CLIENT_APPROVAL', preliminary_cost = 150 WHERE id = request_id;
    BEGIN
        UPDATE request SET status = 'В ремонте', waiting_reason = NULL WHERE id = request_id;
        RAISE EXCEPTION 'Ремонт без согласия принят';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
    UPDATE request SET status = 'В ремонте', waiting_reason = NULL, client_approved = true,
        approval_at = now(), approval_method = 'Телефон' WHERE id = request_id;
    UPDATE request SET status = 'Ожидание', waiting_reason = 'CLIENT_APPROVAL', preliminary_cost = 160 WHERE id = request_id;
    BEGIN
        UPDATE request SET status = 'Отменена', waiting_reason = NULL WHERE id = request_id;
        RAISE EXCEPTION 'Отмена после начала ремонта без оператора принята';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
    IF EXISTS (SELECT FROM request WHERE id = request_id AND client_approved) THEN
        RAISE EXCEPTION 'Старое согласие сохранилось после изменения цены';
    END IF;
    UPDATE work SET cost = 110 WHERE id = work_id;
    UPDATE request SET status = 'В ремонте', waiting_reason = NULL, client_approved = true,
        approval_at = now(), approval_method = 'Телефон' WHERE id = request_id;
    UPDATE work SET status = 'Выполняется' WHERE id = work_id;
    BEGIN
        UPDATE request SET status = 'Готова', total_cost = 160 WHERE id = request_id;
        RAISE EXCEPTION 'Выдача с незавершённой работой принята';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
    UPDATE work SET status = 'Завершена' WHERE id = work_id;
    UPDATE request SET status = 'Готова', total_cost = 160 WHERE id = request_id;
    INSERT INTO payment(request_id, amount, paid_at, status) VALUES (request_id, 150, now(), 'Оплачено');
    BEGIN
        UPDATE request SET status = 'Закрыта', issued_at = now() WHERE id = request_id;
        RAISE EXCEPTION 'Закрытие с неправильной суммой принято';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
    UPDATE payment p SET amount = 160 WHERE p.request_id = request_lifecycle_checks.request_id;
    UPDATE request SET status = 'Закрыта', issued_at = now() WHERE id = request_id;
    IF (
        SELECT array_agg(h.new_status::text ORDER BY h.id) FROM status_history h
        WHERE h.request_id = request_lifecycle_checks.request_id
    ) IS DISTINCT FROM ARRAY['Принята','На диагностике','Ожидание','В ремонте','Ожидание','В ремонте','Готова','Закрыта'] OR (
        SELECT count(*) FROM status_history h
        WHERE h.request_id = request_lifecycle_checks.request_id AND h.new_status = 'Ожидание' AND h.reason = 'CLIENT_APPROVAL'
    ) <> 2 THEN
        RAISE EXCEPTION 'История переходов неполная';
    END IF;
END;
$$;
ROLLBACK;
\echo PASS: переходы заявки, расчёт оплаты и история
