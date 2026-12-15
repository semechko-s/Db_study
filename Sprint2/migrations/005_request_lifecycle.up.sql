BEGIN;

ALTER TABLE request
    ADD COLUMN approval_method text,
    ADD COLUMN status_change_reason text;
ALTER TABLE diagnosis ADD COLUMN cost numeric(12,2) NOT NULL DEFAULT 0 CHECK (cost >= 0);
ALTER TABLE used_part ADD COLUMN unit_price numeric(12,2) CHECK (unit_price >= 0);

-- Historical rows have no price snapshot. Leave them intact.
CREATE FUNCTION snapshot_used_part_price() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    SELECT price INTO NEW.unit_price FROM part WHERE id = NEW.part_id;
    RETURN NEW;
END;
$$;
CREATE TRIGGER used_part_snapshot_price
BEFORE INSERT OR UPDATE OF part_id ON used_part
FOR EACH ROW EXECUTE FUNCTION snapshot_used_part_price();

CREATE FUNCTION enforce_request_transition() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    reason text := NULLIF(btrim(NEW.status_change_reason), '');
    expected_amount numeric;
BEGIN
    IF NEW.id IS DISTINCT FROM OLD.id THEN
        RAISE EXCEPTION 'Номер заявки неизменяем' USING ERRCODE = '23514';
    END IF;
    IF NEW.status = OLD.status THEN
        RETURN NEW;
    END IF;

    IF NOT (
        (OLD.status = 'Создана' AND NEW.status = 'Принята')
        OR (OLD.status = 'Принята' AND NEW.status = 'На диагностике')
        OR (OLD.status = 'На диагностике' AND NEW.status = 'Ожидание')
        OR (OLD.status = 'Ожидание' AND NEW.status = 'В ремонте')
        OR (OLD.status = 'В ремонте' AND NEW.status IN ('Ожидание', 'Готова'))
        OR (OLD.status = 'Готова' AND NEW.status = 'Закрыта')
        OR (NEW.status = 'Отменена' AND (
            (OLD.status IN ('Создана', 'Принята', 'На диагностике', 'Ожидание') AND NOT EXISTS (
                SELECT FROM status_history WHERE request_id = NEW.id AND new_status = 'В ремонте'
            ))
            OR (OLD.status IN ('Ожидание', 'В ремонте', 'Готова') AND reason IS NOT NULL AND EXISTS (
                SELECT FROM employee WHERE id = NEW.operator_id AND specialization = 'Оператор'
            ))
        ))
    ) THEN
        RAISE EXCEPTION 'Недопустимый переход заявки: % → %', OLD.status, NEW.status USING ERRCODE = '23514';
    END IF;

    IF NEW.status = 'Принята' AND NEW.received_at IS NULL THEN
        RAISE EXCEPTION 'Требуется отметка о приёме оборудования' USING ERRCODE = '23514';
    END IF;
    IF NEW.status = 'На диагностике' AND NOT EXISTS (
        SELECT FROM master_assignment WHERE request_id = NEW.id AND is_active
    ) THEN
        RAISE EXCEPTION 'Требуется активное назначение мастера' USING ERRCODE = '23514';
    END IF;
    IF NEW.status = 'Ожидание' THEN
        IF NEW.waiting_reason IS NULL OR NEW.preliminary_cost IS NULL OR NOT EXISTS (
            SELECT FROM diagnosis WHERE request_id = NEW.id AND btrim(result) <> ''
        ) OR NOT EXISTS (SELECT FROM work WHERE request_id = NEW.id) THEN
            RAISE EXCEPTION 'Требуются причина ожидания, диагностика, работы и предварительная стоимость' USING ERRCODE = '23514';
        END IF;
        IF OLD.status = 'В ремонте' THEN
            IF NEW.waiting_reason <> 'CLIENT_APPROVAL' OR NEW.preliminary_cost IS NOT DISTINCT FROM OLD.preliminary_cost THEN
                RAISE EXCEPTION 'Повторное согласование требует новой стоимости и причины CLIENT_APPROVAL' USING ERRCODE = '23514';
            END IF;
            NEW.client_approved := false;
            NEW.approval_at := NULL;
            NEW.approval_method := NULL;
        END IF;
        reason := NEW.waiting_reason;
    END IF;
    IF NEW.status = 'В ремонте' AND (
        NOT NEW.client_approved OR NEW.approval_at IS NULL OR NULLIF(btrim(NEW.approval_method), '') IS NULL
    ) THEN
        RAISE EXCEPTION 'Требуется согласие клиента с датой и способом подтверждения' USING ERRCODE = '23514';
    END IF;
    IF NEW.status = 'Готова' AND (
        EXISTS (SELECT FROM work WHERE request_id = NEW.id AND status NOT IN ('Завершена', 'Отменена'))
        OR EXISTS (
            SELECT FROM repair r JOIN work w ON w.id = r.work_id
            WHERE w.request_id = NEW.id AND r.status NOT IN ('Завершён', 'Отменён')
        )
    ) THEN
        RAISE EXCEPTION 'Перед выдачей необходимо завершить или отменить работы и ремонты' USING ERRCODE = '23514';
    END IF;
    IF NEW.status = 'Закрыта' THEN
        IF EXISTS (
            SELECT FROM used_part u JOIN repair r ON r.id = u.repair_id JOIN work w ON w.id = r.work_id
            WHERE w.request_id = NEW.id AND u.unit_price IS NULL
        ) THEN
            RAISE EXCEPTION 'Для списанных запчастей требуется подтверждённая цена списания' USING ERRCODE = '23514';
        END IF;
        SELECT
            COALESCE((SELECT cost FROM diagnosis WHERE request_id = NEW.id), 0)
            + COALESCE((SELECT sum(cost) FROM work WHERE request_id = NEW.id AND status = 'Завершена'), 0)
            + COALESCE((
                SELECT sum(u.quantity * u.unit_price)
                FROM used_part u JOIN repair r ON r.id = u.repair_id JOIN work w ON w.id = r.work_id
                WHERE w.request_id = NEW.id
            ), 0)
        INTO expected_amount;
        IF NEW.issued_at IS NULL OR NEW.total_cost IS DISTINCT FROM expected_amount OR NOT EXISTS (
            SELECT FROM payment WHERE request_id = NEW.id AND amount = expected_amount
                AND status = CASE WHEN expected_amount = 0 THEN 'Не требуется' ELSE 'Оплачено' END
            FOR SHARE
        ) THEN
            RAISE EXCEPTION 'Для закрытия требуются выдача и расчётная оплата %', expected_amount USING ERRCODE = '23514';
        END IF;
    END IF;

    INSERT INTO status_history(request_id, old_status, new_status, reason, changed_at)
    VALUES (NEW.id, OLD.status, NEW.status, COALESCE(reason, 'Смена статуса'), clock_timestamp());
    NEW.status_change_reason := NULL;
    RETURN NEW;
END;
$$;

CREATE TRIGGER request_lifecycle
BEFORE UPDATE ON request
FOR EACH ROW EXECUTE FUNCTION enforce_request_transition();

COMMIT;
