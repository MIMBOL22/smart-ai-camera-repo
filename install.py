#!/usr/bin/env python3
"""Интерактивная установка Frigate: спрашивает данные камеры и создаёт config.yml."""

from __future__ import annotations

import getpass
import ipaddress
import os
import shutil
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent
FRIGATE_DIR = ROOT / "frigate"
TEMPLATE = FRIGATE_DIR / "config" / "config.example.yml"
CONFIG = FRIGATE_DIR / "config" / "config.yml"


def ask_camera_ip() -> str:
    while True:
        value = input("IP камеры: ").strip()
        try:
            ipaddress.ip_address(value)
            return value
        except ValueError:
            print("  Некорректный IP-адрес, попробуйте ещё раз.")


def ask_non_empty(prompt: str) -> str:
    while True:
        value = input(prompt).strip()
        if value:
            return value
        print("  Поле не может быть пустым.")


def main() -> int:
    if not TEMPLATE.is_file():
        print(f"Не найден шаблон конфигурации: {TEMPLATE}", file=sys.stderr)
        return 1

    print("Установка Frigate. Введите данные камеры (они сохранятся только в frigate/config/config.yml).")
    camera_host = ask_camera_ip()
    camera_user = ask_non_empty("Логин камеры: ")
    camera_password = getpass.getpass("Пароль камеры: ")
    while not camera_password:
        print("  Пароль не может быть пустым.")
        camera_password = getpass.getpass("Пароль камеры: ")

    CONFIG.parent.mkdir(parents=True, exist_ok=True)
    if CONFIG.exists():
        backup = CONFIG.with_name("config.yml.bak")
        shutil.copy2(CONFIG, backup)
        os.chmod(backup, 0o600)
        print(f"Существующий config.yml сохранён в {backup.name}")

    text = TEMPLATE.read_text(encoding="utf-8")
    text = text.replace("192.168.1.123", camera_host)
    text = text.replace("CAMERA_USER", camera_user)
    text = text.replace("CAMERA_PASSWORD", camera_password)
    CONFIG.write_text(text, encoding="utf-8")
    os.chmod(CONFIG, 0o600)
    (FRIGATE_DIR / "storage").mkdir(exist_ok=True)

    print()
    print("Готово: frigate/config/config.yml создан (права 600).")
    print("Дальше выполните: chmod +x start.sh && ./start.sh")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
