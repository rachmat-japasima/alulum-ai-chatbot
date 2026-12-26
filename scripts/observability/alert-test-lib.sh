#!/usr/bin/env bash
# Alertmanager email-path test helpers. Pure shell/metric parsing: no network,
# SMTP, container, or secret output. Only the email integration is observed.

alert_email_counter() {
  local name="$1" output="$2"
  awk -v n="$name" '
    {
      key = $1
      sub(/\{.*/, "", key)
      if (key == n && $0 ~ /[,\{]integration="email"[,\}]/) {
        sum += $NF
      }
    }
    END { printf "%.0f\n", sum + 0 }
  ' <<<"$output"
}

# Polls metrics until the email notification total increases, then keeps polling
# for settle_seconds. Fails closed if the email failed counter increases at any
# point. Never prints metric lines, labels, addresses, or credentials.
alert_wait_email_attempt() {
  local metrics_fn="$1" wait_seconds="$2" settle_seconds="$3"
  local before_total="$4" before_failed="$5"
  local i now now_total now_failed observed=0

  for ((i = 1; i <= wait_seconds; i++)); do
    sleep 1
    if ! now="$("$metrics_fn" 2>/dev/null)"; then
      continue
    fi
    now_total="$(alert_email_counter alertmanager_notifications_total "$now")"
    now_failed="$(alert_email_counter alertmanager_notifications_failed_total "$now")"
    if [ "$now_failed" -gt "$before_failed" ]; then
      echo "FAIL: Alertmanager email failed counter increased while waiting; check SMTP/receiver configuration without printing credentials" >&2
      return 1
    fi
    if [ "$now_total" -gt "$before_total" ]; then
      observed=1
      break
    fi
  done
  if [ "$observed" -ne 1 ]; then
    echo "FAIL: no Alertmanager email notification attempt observed within ${wait_seconds}s; check SMTP/receiver configuration without printing credentials" >&2
    return 1
  fi

  for ((i = 1; i <= settle_seconds; i++)); do
    sleep 1
    if ! now="$("$metrics_fn" 2>/dev/null)"; then
      echo "FAIL: Alertmanager metrics became unreadable during the ${settle_seconds}s post-attempt settle window; cannot prove the email failed counter stayed unchanged" >&2
      return 1
    fi
    now_failed="$(alert_email_counter alertmanager_notifications_failed_total "$now")"
    if [ "$now_failed" -gt "$before_failed" ]; then
      echo "FAIL: Alertmanager email failed counter increased during the ${settle_seconds}s post-attempt settle window; no delivery claim is made and SMTP/receiver configuration must be checked without printing credentials" >&2
      return 1
    fi
  done

  echo "PASS_ATTEMPT: Alertmanager accepted the synthetic alert and observed an email notification attempt; email failed counter stayed unchanged through the ${settle_seconds}s post-attempt settle window"
  echo "PENDING_OWNER_RECEIPT: owner must confirm actual receipt in the configured inbox; Alertmanager counters are not delivery or receipt proof"
  return 0
}
