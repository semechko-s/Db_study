#!/usr/bin/env python3
"""Добавляет учебные данные PostgreSQL + MongoDB. Нужны psql и mongosh."""
import json
import os
from pathlib import Path
import subprocess
import sys

directory = Path(__file__).resolve().parent
if not os.environ.get("DATABASE_URL"):
    sys.exit("Задай DATABASE_URL для отдельной учебной базы PostgreSQL")
try:
    result = subprocess.run(
        ["psql", "--dbname", os.environ["DATABASE_URL"], "-XqAt", "-v", "ON_ERROR_STOP=1", "-f", str(directory / "seed_demo.sql")],
        check=True, text=True, capture_output=True,
    )
    identifiers = json.loads(result.stdout)
    environment = dict(os.environ, API_DEMO_IDS=json.dumps(identifiers))
    subprocess.run(
        ["mongosh", os.environ.get("MONGODB_URI", "mongodb://127.0.0.1:27017"), "--quiet", "--file", str(directory / "seed_demo.js")],
        env=environment, check=True,
    )
except FileNotFoundError:
    sys.exit("Нужны команды psql и mongosh в PATH")
except subprocess.CalledProcessError as error:
    # Команда содержит DATABASE_URL: не печатаем её вместе с паролем.
    sys.exit("Генератор остановлен. Проверь доступность БД и применённые миграции. Уже добавленные SQL-строки сохраняются; повторный запуск добавит новый набор.")
print("Учебные ID для HTTP-запросов:")
print(json.dumps(identifiers, ensure_ascii=False))
