#!/bin/sh
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
project_dir=$(CDPATH= cd -- "$script_dir/../.." && pwd)
model_root="$project_dir/models"
state_root="$model_root/runtime-state"
workspace="$model_root/workspace"
model_id=${2:-vllm-sr/Vela-2.0-0.8B}

host_os=unknown
case $(uname -s) in Linux) host_os=linux;; Darwin) host_os=darwin;; esac
# The desktop app selects this script on Linux only. Contract tests run the
# Linux contract on other hosts through this explicit emulation value.
[ -z "${DECISION_GATEWAY_MODEL_OS:-}" ] || host_os=$DECISION_GATEWAY_MODEL_OS
[ "$host_os" = linux ] || { printf '%s\n' 'Linux 전용 모델 스크립트입니다.' >&2; exit 1; }

case "${1:-}" in
  start|prepare-start|delete)
    case "$model_id" in
      vllm-sr/Decision-2.0-Kai-0.6B) model_dir='vllm-sr--Decision-2.0-Kai-0.6B'; min_memory=3221225472; recommended=4 ;;
      vllm-sr/Vela-2.0-0.8B) model_dir='vllm-sr--Vela-2.0-0.8B'; min_memory=4294967296; recommended=6 ;;
      *) printf '%s\n' '지원하지 않는 모델입니다.' >&2; exit 1 ;;
    esac ;;
esac

# select_runtime mirrors the app rule: an explicit CONTAINER_RUNTIME value
# wins with no fallback, otherwise docker is preferred and podman substitutes.
select_runtime() {
    explicit=${CONTAINER_RUNTIME:-}
    case "$explicit" in
      docker|podman)
        command -v "$explicit" >/dev/null 2>&1 || { printf '명시한 컨테이너 런타임이 설치되어 있지 않습니다: %s. %s를 설치하거나 CONTAINER_RUNTIME을 다른 값으로 바꾼 뒤 다시 시도하세요.\n' "$explicit" "$explicit" >&2; return 1; }
        runtime=$explicit
        runtime_source=environment
        ;;
      '')
        runtime=
        for candidate in docker podman; do
          if command -v "$candidate" >/dev/null 2>&1; then runtime=$candidate; break; fi
        done
        [ -n "$runtime" ] || { printf '%s\n' '컨테이너 런타임을 찾지 못했습니다. Docker 또는 Podman을 설치한 뒤 다시 시도하세요.' >&2; return 1; }
        runtime_source=auto
        ;;
      *) printf 'CONTAINER_RUNTIME에 지원되지 않는 값이 설정되었습니다: %s. docker 또는 podman만 사용하세요.\n' "$explicit" >&2; return 1 ;;
    esac
    export CONTAINER_RUNTIME=$runtime
}

check_container_connection() {
    [ -n "${runtime:-}" ] || select_runtime || return 1
    "$runtime" info >/dev/null 2>&1 || {
      printf '%s에 연결할 수 없습니다. %s를 실행 중으로 놓고 선택된 연결을 확인하세요. rootless Podman이면 사용자 서비스 권한도 확인하세요.\n' "$runtime" "$runtime" >&2
      return 1
    }
}

# Reports the container runtime allocation, never the host total. An answer
# that cannot be read is reported as unknown instead of a fake zero.
check_container_memory() {
    [ -n "${runtime:-}" ] || select_runtime || return 1
    case "$runtime" in
      docker) template='{{.MemTotal}}' ;;
      podman) template='{{.Host.MemTotal}}' ;;
      *) printf '지원하지 않는 컨테이너 런타임입니다: %s\n' "$runtime" >&2; return 1 ;;
    esac
    check_container_connection || return 1
    memory=$("$runtime" info --format "$template" 2>/dev/null) || memory=
    case "$memory" in ''|*[!0-9]*)
      printf '%s의 사용 가능 메모리를 확인할 수 없습니다. 런타임이 정상 실행 중인지 확인한 뒤 다시 시도하세요.\n' "$runtime" >&2
      return 1 ;;
    esac
    memory_gib=$(awk -v bytes="$memory" 'BEGIN { printf "%.1f", bytes / 1073741824 }')
    printf '컨테이너 런타임: %s · 컨테이너 사용 가능 메모리: %s GiB\n' "$runtime" "$memory_gib"
    if [ "$memory" -lt "$min_memory" ]; then
      printf '선택한 모델을 실행하기에 컨테이너 메모리가 부족합니다. 약 %s GiB 이상을 할당하세요.\n' "$recommended" >&2
      printf '%s\n' '컨테이너 런타임의 메모리를 늘린 뒤 다시 시도하세요.' >&2
      return 1
    fi
}

# vLLM-SR must honour the selected runtime. Prefer the explicit CLI option;
# accept the documented environment variable form. When the installed CLI
# advertises neither, or the help query itself fails, stop with a
# compatibility error and an update notice instead of relying on vLLM-SR
# auto-detection, even when only one runtime is installed.
require_runtime_control() {
    [ -n "${runtime:-}" ] || select_runtime || return 1
    if ! serve_help=$(vllm-sr serve --help 2>/dev/null); then serve_help=; fi
    case "$serve_help" in *--container-runtime*) runtime_flag=--container-runtime;; *) runtime_flag=;; esac
    if [ -n "$runtime_flag" ]; then return 0; fi
    case "$serve_help" in *CONTAINER_RUNTIME*) return 0 ;; esac
    printf '%s\n' '설치된 vLLM-SR이 컨테이너 런타임 선택(--container-runtime 또는 CONTAINER_RUNTIME)을 지원하는지 확인하지 못했습니다. ./scripts/linux/model.sh install 로 vLLM-SR을 갱신한 뒤 다시 시도하세요.' >&2
    return 1
}

case "${1:-}" in
  install)
    command -v curl >/dev/null 2>&1 || { printf '%s\n' 'curl이 필요합니다.' >&2; exit 1; }
    command -v python3 >/dev/null 2>&1 || { printf '%s\n' 'Python 3.10 이상이 필요합니다.' >&2; exit 1; }
    printf '%s\n' '공식 vllm-sr 개발 채널 설치 프로그램을 다운로드합니다. 이 설치는 vLLM-SR 패키지만 설치하며 Docker나 Podman은 설치하지 않습니다.'
    tmp=$(mktemp "${TMPDIR:-/tmp}/decision-gateway-installer.XXXXXXXX")
    trap 'rm -f "$tmp"' EXIT HUP INT TERM
    curl -fsSL https://vllm-sr.ai/install.sh -o "$tmp"
    bash "$tmp" --channel dev --no-launch
    ;;
  start|status|stop|delete)
    command -v vllm-sr >/dev/null 2>&1 || { printf '%s\n' 'vllm-sr을 찾을 수 없습니다. ./scripts/linux/model.sh install 실행 후 새 터미널을 여세요.' >&2; exit 1; }
    mkdir -p "$state_root" "$workspace"
    export XDG_STATE_HOME="$state_root"
    cd "$workspace"
    case "$1" in
      start)
        case "$model_id" in
          vllm-sr/Vela-2.0-0.8B) printf '%s\n' 'Vela-2.0-0.8B: CPU에서는 요청마다 수초가 걸릴 수 있습니다.' ;;
        esac
        check_container_memory || exit 1
        require_runtime_control || exit 1
        printf '모델 저장 위치: %s\n' "$state_root/vllm-sr/engine/$model_dir/models"
        printf '%s\n' '모델 준비 제한시간: 최대 2시간. 다운로드와 CPU 로딩 상태를 확인하세요.'
        export VLLM_SRUN_READY_TIMEOUT=2h
        set -- vllm-sr serve "$model_id" --engine --platform cpu --startup-timeout 7500 --recipe-env VLLM_SRUN_READY_TIMEOUT
        [ -z "${runtime_flag:-}" ] || set -- "$@" --container-runtime "$runtime"
        exec "$@"
        ;;
      status)
        check_container_connection || exit 1
        require_runtime_control || exit 1
        exec vllm-sr status
        ;;
      stop)
        require_runtime_control || exit 1
        exec vllm-sr stop
        ;;
      delete)
        cache="$state_root/vllm-sr/engine/$model_dir/models"
        [ ! -L "$model_root" ] && [ ! -L "$state_root" ] && [ ! -L "$state_root/vllm-sr" ] && [ ! -L "$state_root/vllm-sr/engine" ] && [ ! -L "$(dirname "$cache")" ] && [ ! -L "$cache" ] || { printf '%s\n' '심볼릭 링크가 포함된 저장 위치는 삭제할 수 없습니다.' >&2; exit 1; }
        # The cache folder is shared by both runtimes, so refuse to delete it
        # while any installed runtime may still be running the model.
        checked=0
        for candidate in docker podman; do
          command -v "$candidate" >/dev/null 2>&1 || continue
          "$candidate" info >/dev/null 2>&1 || { printf '%s에 연결할 수 없어 실행 중인 모델 여부를 확인하지 못했습니다. 삭제하지 않았습니다.\n' "$candidate" >&2; exit 1; }
          running=$("$candidate" ps --filter 'name=^/vllm-sr-router-container$' --format '{{.Names}}' 2>/dev/null) || { printf '%s에서 실행 중인 모델을 확인하지 못했습니다. 삭제하지 않았습니다.\n' "$candidate" >&2; exit 1; }
          [ -z "$running" ] || { printf '%s에서 실행 중인 모델을 먼저 종료한 뒤 삭제하세요.\n' "$candidate" >&2; exit 1; }
          checked=$((checked + 1))
        done
        [ "$checked" -gt 0 ] || { printf '%s\n' '컨테이너 런타임을 찾을 수 없어 실행 중인 모델 여부를 확인하지 못했습니다. 삭제하지 않았습니다.' >&2; exit 1; }
        if [ -d "$cache" ]; then rm -rf -- "$cache"; printf '모델 캐시 삭제 완료: %s\n' "$cache"; else printf '%s\n' '삭제할 모델 캐시가 없습니다.'; fi
        ;;
    esac
    ;;
  prepare-start)
    if ! command -v vllm-sr >/dev/null 2>&1; then
      printf '%s\n' 'vllm-sr이 없어 vLLM-SR 런타임 패키지를 설치합니다. Docker나 Podman은 이 단계에서 설치되지 않습니다.'
      /bin/sh "$script_dir/model.sh" install
      PATH="$HOME/.local/bin:$PATH"
      export PATH
      command -v vllm-sr >/dev/null 2>&1 || { printf '%s\n' '설치 후 vllm-sr을 찾을 수 없습니다. 설치 결과와 PATH를 확인하세요.' >&2; exit 1; }
    else
      printf '%s\n' '설치된 vllm-sr 런타임을 사용합니다.'
    fi
    select_runtime || exit 1
    if ! check_container_connection; then
      printf '%s\n' '선택한 컨테이너 런타임을 시작한 후 다시 시도하세요.' >&2
      exit 1
    fi
    printf '%s\n' '모델 파일이 없으면 다운로드하고, 있으면 런타임 캐시를 사용합니다.'
    exec /bin/sh "$script_dir/model.sh" start "$model_id"
    ;;
  start-colima|configure-colima)
    printf '%s\n' 'Colima 관련 작업은 macOS에서만 사용할 수 있습니다.' >&2
    exit 1
    ;;
  *) printf '%s\n' '사용법: ./scripts/linux/model.sh {install|prepare-start|start|status|stop|delete}' ; exit 1 ;;
esac
