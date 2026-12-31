#!/usr/bin/env bash
# Invoked by Node from the repository root, also via the default WSL distro.
set -euo pipefail
umask 077
export GOMAXPROCS="${GOMAXPROCS:-4}"
export GOWORK=off GOTOOLCHAIN=local GOENV=off GOFLAGS=-mod=readonly CGO_ENABLED=1
cache="${XDG_CACHE_HOME:-$HOME/.cache}/eat-in-wust"
tools="$cache/go1.26.11-pg17.11-linux-x64"
if [[ $(uname -s) != Linux || $(id -u) == 0 ]]; then
  echo '请以普通用户在 Linux 或 WSL 2 中运行。' >&2
  exit 1
fi
if ! command -v gcc >/dev/null || ! command -v tar >/dev/null; then
  echo '请先安装 GCC、libc 开发头文件和 tar，例如 Ubuntu 的 build-essential 和 tar。' >&2
  exit 1
fi
if [[ $1 == install || $1 == install-cached ]]; then
  if [[ $(uname -m) != x86_64 ]]; then
    echo '自动安装仅适用于 Linux x86_64，其他架构请使用本机 Go 和 PostgreSQL 17。' >&2
    exit 1
  fi
  if [[ ! -f "$tools/.ready" ]]; then
    mkdir -p "$cache"
    tmp=$(mktemp -d "$cache/install.XXXXXXXX")
    mkdir "$tmp/pg"
    tar -xzf .local-data/packages/go.tar.gz -C "$tmp"
    tar -xzf .local-data/packages/postgres.tgz -C "$tmp/pg" --strip-components=1
    (
      cd "$tmp/pg/native/lib"
      for lib in libpq.so.5.17 libicuuc.so.60.2 libicudata.so.60.2 libicui18n.so.60.2 libpgtypes.so.3.17 libecpg.so.6.17 libecpg_compat.so.3.17; do
        test -e "${lib%.*}" || ln -s "$lib" "${lib%.*}"
      done
    )
    "$tmp/go/bin/go" version
    LD_LIBRARY_PATH="$tmp/pg/native/lib" "$tmp/pg/native/bin/postgres" --version
    touch "$tmp/.ready"
    mv -Tn "$tmp" "$tools"
    test -f "$tools/.ready"
  fi
fi
if [[ -f "$tools/.ready" ]]; then
  export PATH="$tools/go/bin:$PATH"
  export DEMO_PG_BIN="$tools/pg/native/bin" DEMO_PG_LIB="$tools/pg/native/lib"
else
  export DEMO_PG_BIN="${PG_BIN:-/usr/lib/postgresql/17/bin}"
  unset DEMO_PG_LIB
fi
if ! command -v go >/dev/null || [[ ! -x "$DEMO_PG_BIN/initdb" ]]; then
  echo '没有找到 Go 或 PostgreSQL 17，请先运行 npm run setup:local。' >&2
  exit 1
fi
# Never pass pre-existing database or provider settings into the development runner.
unset NODE_ENV DATABASE_URL GO_TEST_DATABASE_URL SESSION_SECRET WECHAT_APP_ID WECHAT_APP_SECRET \
  DIRECTUS_INTERNAL_URL DIRECTUS_BACKOFFICE_SHARED_SECRET AI_MODERATION_URL \
  API_HOST API_PORT MEDIA_STORAGE_ROOT PUBLIC_ROOT REQUIRED_SCHEMA_LAYOUT \
  DEMO_TEST_PASSWORD DEMO_TEST_PGDATA DEMO_TEST_PORT GO_TEST_IMAGE_FILE GO_TEST_IMAGE_LIMITS GO_TEST_IMAGE_LIMITS_CHILD
for key in ${!TEST_@}; do unset "$key"; done
for key in ${!PG@}; do unset "$key"; done
if [[ $1 == install-cached ]]; then
  export GOPROXY="file://$PWD/.local-data/goproxy"
fi
cd backend-go
case $1 in
  install|install-cached)
    # Install only modules used by the default build and tests.
    for attempt in 1 2 3; do
      if go list -deps -test ./... >/dev/null && go mod verify; then exit 0; fi
      if [[ $attempt == 3 || ${GOPROXY:-} == file:* ]]; then
        echo 'Go 依赖准备失败，请检查网络和模块校验信息后重试 npm run setup:local。' >&2
        exit 1
      fi
      echo "模块下载未完成，重试 $attempt/2" >&2
    done
    ;;
  check|serve)
    if [[ $1 == check ]]; then
      go mod verify
      go vet ./...
    fi
    exec go run ./cmd/local "$1"
    ;;
  *) exit 2 ;;
esac
