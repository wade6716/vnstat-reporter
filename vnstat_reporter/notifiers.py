"""Notification channels: SMTP Email and Telegram Bot."""

from __future__ import annotations

import json
import logging
import smtplib
import time
import urllib.error
import urllib.request
from email.message import EmailMessage
from email.utils import formataddr
from typing import Callable, TypeVar

from .analytics import TrafficReport
from .config import Config, EmailConfig, TelegramConfig
from .formatter import (
    format_html_email,
    format_plain_text,
    format_subject,
    format_telegram_html,
)

logger = logging.getLogger(__name__)
T = TypeVar("T")

TELEGRAM_MAX_LEN = 4096


class NotificationError(RuntimeError):
    """Raised when a notification channel fails after all retries."""


def _with_retry(
    func: Callable[[], T],
    retries: int,
    delay: float,
    action_name: str,
    redact_secrets: tuple[str, ...] = (),
) -> T:
    last_exc: Exception | None = None
    for attempt in range(1, max(1, retries) + 1):
        try:
            return func()
        except Exception as exc:  # noqa: BLE001
            last_exc = exc
            safe_err = _redact(str(exc), redact_secrets)
            if attempt < retries:
                logger.warning(
                    "%s failed (attempt %d/%d): %s. Retrying in %.1fs...",
                    action_name,
                    attempt,
                    retries,
                    safe_err,
                    delay,
                )
                if delay > 0:
                    time.sleep(delay)
            else:
                logger.error("%s failed after %d attempts: %s", action_name, retries, safe_err)

    safe_final = _redact(str(last_exc), redact_secrets)
    raise NotificationError(f"{action_name} failed: {safe_final}") from last_exc


def _redact(text: str, secrets: tuple[str, ...]) -> str:
    masked = text
    for secret in secrets:
        if secret:
            masked = masked.replace(secret, "***")
    return masked


def send_email_report(
    email_cfg: EmailConfig,
    report: TrafficReport,
    lang: str,
    retries: int = 3,
    retry_delay: float = 5.0,
) -> None:
    """Send report via SMTP with automatic SSL/STARTTLS, HTML+plain, and retries."""
    subject = format_subject(report, lang)
    plain_body = format_plain_text(report, lang)
    html_body = format_html_email(report, lang) if email_cfg.use_html else None

    msg = EmailMessage()
    msg["From"] = formataddr((email_cfg.from_name, email_cfg.user))
    msg["To"] = ", ".join(email_cfg.receivers)
    msg["Subject"] = subject
    msg.set_content(plain_body, subtype="plain", charset="utf-8")
    if html_body:
        msg.add_alternative(html_body, subtype="html", charset="utf-8")

    def _deliver() -> None:
        if email_cfg.port == 465:
            with smtplib.SMTP_SSL(email_cfg.server, email_cfg.port, timeout=email_cfg.timeout) as server:
                server.login(email_cfg.user, email_cfg.password)
                server.send_message(msg, from_addr=email_cfg.user, to_addrs=list(email_cfg.receivers))
        else:
            with smtplib.SMTP(email_cfg.server, email_cfg.port, timeout=email_cfg.timeout) as server:
                server.ehlo()
                server.starttls()
                server.ehlo()
                server.login(email_cfg.user, email_cfg.password)
                server.send_message(msg, from_addr=email_cfg.user, to_addrs=list(email_cfg.receivers))

    _with_retry(
        _deliver,
        retries=retries,
        delay=retry_delay,
        action_name="SMTP email delivery",
        redact_secrets=(email_cfg.password,),
    )
    logger.info("Email report sent successfully to %d recipient(s).", len(email_cfg.receivers))


def _split_telegram_message(text: str, max_len: int = TELEGRAM_MAX_LEN) -> list[str]:
    """Split oversized Telegram message cleanly along line boundaries."""
    if len(text) <= max_len:
        return [text]

    chunks: list[str] = []
    current_lines: list[str] = []
    current_len = 0

    for line in text.splitlines(keepends=True):
        if len(line) > max_len:
            if current_lines:
                chunks.append("".join(current_lines))
                current_lines = []
                current_len = 0
            for start in range(0, len(line), max_len):
                chunks.append(line[start : start + max_len])
            continue

        if current_len + len(line) > max_len and current_lines:
            chunks.append("".join(current_lines))
            current_lines = [line]
            current_len = len(line)
        else:
            current_lines.append(line)
            current_len += len(line)

    if current_lines:
        chunks.append("".join(current_lines))
    return chunks


def _post_telegram_message(
    tg_cfg: TelegramConfig,
    chat_id: str,
    text: str,
    disable_notification: bool,
) -> None:
    url = f"{tg_cfg.api_base}/bot{tg_cfg.bot_token}/sendMessage"
    payload: dict[str, object] = {
        "chat_id": chat_id,
        "text": text,
        "parse_mode": "HTML",
        "disable_web_page_preview": True,
        "disable_notification": disable_notification,
    }
    if tg_cfg.topic_id is not None:
        payload["message_thread_id"] = tg_cfg.topic_id

    data = json.dumps(payload).encode("utf-8")
    req = urllib.request.Request(
        url,
        data=data,
        headers={"Content-Type": "application/json"},
        method="POST",
    )

    if tg_cfg.proxy:
        opener = urllib.request.build_opener(
            urllib.request.ProxyHandler({"http": tg_cfg.proxy, "https": tg_cfg.proxy})
        )
    else:
        opener = urllib.request.build_opener()

    try:
        with opener.open(req, timeout=tg_cfg.timeout) as resp:
            raw = resp.read().decode("utf-8", errors="replace")
            body = json.loads(raw)
            if not body.get("ok"):
                desc = body.get("description", "Unknown Telegram API error")
                raise NotificationError(f"Telegram API error: {desc}")
    except urllib.error.HTTPError as exc:
        err_body = exc.read().decode("utf-8", errors="replace")
        try:
            desc = json.loads(err_body).get("description", err_body)
        except json.JSONDecodeError:
            desc = err_body
        raise NotificationError(f"Telegram HTTP {exc.code}: {desc}") from exc


def send_telegram_report(
    tg_cfg: TelegramConfig,
    report: TrafficReport,
    lang: str,
    retries: int = 3,
    retry_delay: float = 5.0,
) -> None:
    """Send report to all configured Telegram chat IDs with retries."""
    message_html = format_telegram_html(report, lang)
    chunks = _split_telegram_message(message_html)
    # Never mute critical/warning alerts even if silent mode is enabled for routine reports
    silent = tg_cfg.disable_notification and report.status_level == "ok"

    for chat_id in tg_cfg.chat_ids:
        for idx, chunk in enumerate(chunks, start=1):
            _with_retry(
                lambda cid=chat_id, txt=chunk: _post_telegram_message(tg_cfg, cid, txt, silent),
                retries=retries,
                delay=retry_delay,
                action_name=f"Telegram delivery (chat={chat_id}, part={idx}/{len(chunks)})",
                redact_secrets=(tg_cfg.bot_token,),
            )

    logger.info("Telegram report sent successfully to %d chat(s).", len(tg_cfg.chat_ids))


def dispatch_notifications(
    config: Config,
    report: TrafficReport,
    channels: list[str],
) -> None:
    """Send report across all active notification channels, reporting any failures."""
    errors: list[str] = []
    for channel in channels:
        try:
            if channel == "email":
                send_email_report(
                    config.email,
                    report,
                    lang=config.report_lang,
                    retries=config.retry_count,
                    retry_delay=config.retry_delay,
                )
            elif channel == "telegram":
                send_telegram_report(
                    config.telegram,
                    report,
                    lang=config.report_lang,
                    retries=config.retry_count,
                    retry_delay=config.retry_delay,
                )
        except Exception as exc:  # noqa: BLE001
            errors.append(f"{channel}: {exc}")

    if errors:
        raise NotificationError("; ".join(errors))
