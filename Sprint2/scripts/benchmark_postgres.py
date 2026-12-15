#!/usr/bin/env python3
"""Run the reservation queries with and without migration 004 on an empty test database."""
import argparse
import json
from pathlib import Path
import re
import statistics
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]
SCRIPT = """
BEGIN;
DO $$
BEGIN
    IF EXISTS (SELECT FROM client) OR EXISTS (SELECT FROM employee) OR EXISTS (SELECT FROM part) THEN
        RAISE EXCEPTION 'Benchmark requires an empty, migrated test database';
    END IF;
    IF to_regclass('idx_part_article') IS NULL OR to_regclass('idx_part_reservation_active_reserved_at') IS NULL THEN
        RAISE EXCEPTION 'Apply migration 004 before running the benchmark';
    END IF;
END;
$$;
SET LOCAL jit = off;
SET LOCAL max_parallel_workers_per_gather = 0;

INSERT INTO client(full_name, phone) VALUES ('Benchmark client', '100');
INSERT INTO employee(full_name, specialization) VALUES ('Benchmark master', 'Мастер');
INSERT INTO equipment(client_id, type, manufacturer, model, status)
SELECT id, 'Test', 'Test', 'Test', 'Зарегистрировано' FROM client WHERE full_name = 'Benchmark client';
INSERT INTO request(equipment_id, description)
SELECT e.id, 'Benchmark ' || n FROM equipment e CROSS JOIN generate_series(1,12000) n
WHERE e.manufacturer = 'Test' AND e.type = 'Test';
INSERT INTO work(request_id, cost) SELECT id, 100 FROM request;
INSERT INTO repair(work_id, master_id, description, cost)
SELECT w.id, e.id, 'Benchmark', 100 FROM work w CROSS JOIN employee e WHERE e.full_name = 'Benchmark master';
INSERT INTO part(name, article, price, stock_quantity)
SELECT 'Benchmark part', 'GEN-PART-' || lpad(n::text, 8, '0'), 100, 10 FROM generate_series(1,3000) n;
WITH repairs AS (SELECT id, row_number() OVER (ORDER BY id) - 1 AS n FROM repair),
parts AS (SELECT id, row_number() OVER (ORDER BY article) - 1 AS n FROM part)
INSERT INTO part_reservation(repair_id, part_id, quantity, reserved_at, status)
SELECT r.id, p.id, 1, TIMESTAMP '2026-01-01' + r.n * interval '1 minute',
    CASE WHEN r.n % 5 = 0 THEN 'Активен' ELSE 'Отменён' END
FROM repairs r JOIN parts p ON p.n = (r.n + r.n / 3000) % 3000;

ANALYZE request, work, repair, part, part_reservation;
CREATE FUNCTION pg_temp.capture_plan(query text) RETURNS jsonb LANGUAGE plpgsql AS $$
DECLARE
    plan jsonb;
BEGIN
    EXECUTE 'EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) ' || query INTO plan;
    RETURN plan->0;
END;
$$;
SELECT jsonb_build_object('server', version(), 'reservations', count(*),
    'active_reservations', count(*) FILTER (WHERE status = 'Активен'))
FROM part_reservation;
"""


def plan_shape(node):
    if node is None:
        return None
    return {
        "node": node["Node Type"],
        **({"index": node["Index Name"]} if "Index Name" in node else {}),
        **({"relation": node["Relation Name"]} if "Relation Name" in node else {}),
        **({"children": [plan_shape(child) for child in node["Plans"]]} if "Plans" in node else {}),
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--runs", type=int, default=7, help="measured runs per condition and query")
    parser.add_argument("psql", nargs=argparse.REMAINDER, help="psql command and connection arguments after --")
    args = parser.parse_args()
    if args.runs < 3:
        parser.error("--runs must be at least 3")
    command = args.psql
    if command[:1] == ["--"]:
        command = command[1:]
    if not command:
        parser.error("provide a psql command targeting an empty migrated database")

    statements = (ROOT / "queries/performance_queries.sql").read_text()
    queries = re.findall(r"^EXPLAIN \(ANALYZE, BUFFERS\)\s+(SELECT\b.*?);", statements, re.MULTILINE | re.DOTALL)
    if len(queries) != 2:
        parser.error("expected two EXPLAIN queries in performance_queries.sql")

    sql = [SCRIPT]
    for pair in range(args.runs):
        conditions = ("indexed", "without_004") if pair % 2 == 0 else ("without_004", "indexed")
        for condition in conditions:
            sql.append("SAVEPOINT benchmark_condition;")
            if condition == "without_004":
                sql.append("DROP INDEX idx_part_article, idx_part_reservation_active_reserved_at;")
            for number, query in enumerate(queries, start=1):
                sql.append(f"DO $$ BEGIN PERFORM pg_temp.capture_plan($query${query}$query$); END $$;")
                sql.append(
                    f"SELECT jsonb_build_object('condition', '{condition}', 'query', {number}, "
                    f"'run', {pair + 1}, 'plan', pg_temp.capture_plan($query${query}$query$));"
                )
            sql.extend(("ROLLBACK TO benchmark_condition;", "RELEASE benchmark_condition;"))
    sql.append("ROLLBACK;")

    result = subprocess.run(
        [*command, "-XqAt", "-v", "ON_ERROR_STOP=1"], input="\n".join(sql), text=True, stdout=subprocess.PIPE,
    )
    if result.returncode:
        sys.exit(result.returncode)
    metadata, *samples = map(json.loads, result.stdout.splitlines())
    summary = {}
    for number in range(1, len(queries) + 1):
        summary[str(number)] = {}
        for condition in ("indexed", "without_004"):
            plans = [row["plan"] for row in samples if row["query"] == number and row["condition"] == condition]
            timings = [plan["Execution Time"] for plan in plans]
            summary[str(number)][condition] = {
                "execution_ms": timings,
                "median_ms": statistics.median(timings),
                "plans": [json.loads(plan) for plan in dict.fromkeys(json.dumps(plan_shape(p["Plan"])) for p in plans)],
            }
    print(json.dumps({"environment": metadata, "queries": summary}, indent=2, ensure_ascii=False))


if __name__ == "__main__":
    main()
