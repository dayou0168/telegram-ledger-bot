#!/usr/bin/env bash
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
umask 077
settings=deploy/tz-ledger.env

init_settings() {
  if [[ -e "$settings" || -L "$settings" ]]; then
    printf '配置已存在，保留原文件 %s\n' "$settings"
    return
  fi
  local db session
  db="$(openssl rand -hex 32)"
  session="$(openssl rand -hex 32)"
  (
    set -o noclobber
    sed -e "s/^TZ_LEDGER_DB_PASSWORD=$/TZ_LEDGER_DB_PASSWORD=$db/" \
        -e "s/^TZ_ADMIN_SESSION_SECRET=$/TZ_ADMIN_SESSION_SECRET=$session/" \
        deploy/tz-ledger.env.example > "$settings"
  )
  printf '已生成 %s，请填写 TZ_BOT_API_BASE、TZ_BOT_TOKEN 和 TZ_HOST_USER_ID。\n' "$settings"
}

compose() {
  docker compose -p tz-ledger --env-file "$settings" -f docker-compose.tz.yml "$@"
}

preflight() {
  compose config -q
  compose build tz-bot
  compose run --no-deps --rm -T tz-bot -tz-check
}

case "${1:-}" in
  init) init_settings ;;
  check) preflight ;;
  start)
    preflight
    compose up -d --wait --wait-timeout 180
    compose ps
    ;;
  status) compose ps ;;
  logs) compose logs --tail 100 tz-bot ;;
  stop) compose stop ;;
  *) printf '用法  bash deploy/tz-ledger.sh {init|check|start|status|logs|stop}\n' >&2; exit 2 ;;
esac
