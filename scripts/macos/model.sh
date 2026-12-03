#!/bin/sh
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
project_dir=$(CDPATH= cd -- "$script_dir/../.." && pwd)
model_root="$project_dir/models"
state_root="$model_root/runtime-state"
workspace="$model_root/workspace"
model_id=${2:-vllm-sr/Vela-2.0-0.8B}
case "${1:-}" in
  start|prepare-start|delete)
    case "$model_id" in
      vllm-sr/Decision-2.0-Kai-0.6B) model_dir='vllm-sr--Decision-2.0-Kai-0.6B'; min_memory=3221225472; recommended=4 ;;
      vllm-sr/Vela-2.0-0.8B) model_dir='vllm-sr--Vela-2.0-0.8B'; min_memory=4294967296; recommended=6 ;;
      *) printf '%s\n' '지원하지 않는 모델입니다.' >&2; exit 1 ;;
    esac ;;
esac

check_container_connection() {
    runtime=${CONTAINER_RUNTIME:-docker}
    case "$runtime" in docker|podman) ;; *) printf '지원하지 않는 컨테이너 런타임입니다: %s\n' "$runtime" >&2; return 1;; esac
    command -v "$runtime" >/dev/null 2>&1 || { printf '%s 명령을 찾지 못했습니다.\n' "$runtime" >&2; return 1; }
    if ! "$runtime" info >/dev/null 2>&1; then
      if [ "$runtime" = docker ] && [ "$(docker context show 2>/dev/null || true)" = colima ]; then
        printf '%s\n' 'Colima의 Docker에 연결할 수 없습니다. 모델 관리의 Colima 시작 버튼으로 실행한 뒤 다시 시도하세요.' >&2
      else
        printf '%s에 연결할 수 없습니다. 컨테이너 런타임과 선택된 연결을 확인하세요.\n' "$runtime" >&2
      fi
      return 1
    fi
}

# Colima can report that its VM has started before the Docker socket is ready.
# Reuse a running VM and wait; never stop/delete it to repair a failed probe.
wait_colima_docker() {
    attempt=0
    while [ "$attempt" -lt 30 ]; do
      [ "$(docker context show 2>/dev/null || true)" = colima ] || {
        printf '%s\n' '[DG_DOCKER_CONTEXT_CHANGED] Docker 연결이 변경되어 준비를 중단했습니다.' >&2
        return 1
      }
      if check_container_connection >/dev/null 2>&1; then return 0; fi
      attempt=$((attempt + 1))
      [ "$attempt" -lt 30 ] || break
      printf 'Docker 연결 준비 대기 중 (%s/30)\n' "$attempt"
      sleep 2
    done
    printf '%s\n' '[DG_COLIMA_DOCKER_NOT_READY] Colima 시작 후에도 Docker 연결을 확인하지 못했습니다. 모델 관리에서 실행 내용을 확인하세요.' >&2
    return 1
}

check_container_memory() {
    runtime=${CONTAINER_RUNTIME:-docker}
    case "$runtime" in
      docker) template='{{.MemTotal}}' ;;
      podman) template='{{.Host.MemTotal}}' ;;
      *) printf '지원하지 않는 컨테이너 런타임입니다: %s\n' "$runtime" >&2; return 1 ;;
    esac
    command -v "$runtime" >/dev/null 2>&1 || { printf '%s 명령을 찾지 못했습니다. 컨테이너 런타임을 설치하고 시작하세요.\n' "$runtime" >&2; return 1; }
    check_container_connection || return 1
    memory=$("$runtime" info --format "$template" 2>/dev/null) || { printf '%s 메모리 할당량을 확인할 수 없습니다.\n' "$runtime" >&2; return 1; }
    case "$memory" in ''|*[!0-9]*) printf '%s 메모리 할당량을 확인할 수 없습니다.\n' "$runtime" >&2; return 1;; esac
    memory_gib=$(awk -v bytes="$memory" 'BEGIN { printf "%.1f", bytes / 1073741824 }')
    printf '컨테이너 런타임: %s · 사용 가능 메모리: %s GiB\n' "$runtime" "$memory_gib"
    # Virtual machines reserve some memory, so an 8 GiB allocation can report less.
    if [ "$memory" -lt "$min_memory" ]; then
      printf '선택한 모델을 실행하기에 컨테이너 메모리가 부족합니다. 약 %s GiB 이상을 할당하세요.\n' "$recommended" >&2
      if [ "$runtime" = docker ] && [ "$(docker context show 2>/dev/null || true)" = colima ]; then
        printf '%s\n' '모델 관리의 Colima 설정에서 메모리를 변경하세요. Colima 재시작 시 다른 컨테이너도 중지됩니다.' >&2
      else
        printf '%s\n' '컨테이너 런타임의 메모리를 늘린 뒤 다시 시도하세요.' >&2
      fi
      return 1
    fi
}

case "${1:-}" in
  prepare-start)
    if ! command -v vllm-sr >/dev/null 2>&1; then
      printf '%s\n' 'vllm-sr이 없어 런타임을 설치합니다.'
      /bin/sh "$script_dir/model.sh" install
      PATH="$HOME/.local/bin:$PATH"
      export PATH
      command -v vllm-sr >/dev/null 2>&1 || { printf '%s\n' '설치 후 vllm-sr을 찾을 수 없습니다. 설치 결과와 PATH를 확인하세요.' >&2; exit 1; }
    else
      printf '%s\n' '설치된 vllm-sr 런타임을 사용합니다.'
    fi
    if ! check_container_connection >/dev/null 2>&1; then
      if [ "${CONTAINER_RUNTIME:-docker}" = docker ] && command -v docker >/dev/null 2>&1 && [ "$(docker context show 2>/dev/null || true)" = colima ]; then
        printf '%s\n' 'Colima가 준비되지 않아 시작을 시도합니다.'
        /bin/sh "$script_dir/model.sh" start-colima
      else
        check_container_connection || true
        printf '%s\n' '선택한 컨테이너 런타임을 시작한 후 다시 시도하세요.' >&2
        exit 1
      fi
    fi
    printf '%s\n' '모델 파일이 없으면 다운로드하고, 있으면 런타임 캐시를 사용합니다.'
    exec /bin/sh "$script_dir/model.sh" start "$model_id"
    ;;
  start-colima)
    command -v colima >/dev/null 2>&1 || { printf '%s\n' 'Colima를 찾지 못했습니다.' >&2; exit 1; }
    [ "$(docker context show 2>/dev/null || true)" = colima ] || {
      printf '%s\n' '[DG_DOCKER_CONTEXT_CHANGED] 현재 Docker 연결이 Colima가 아닙니다. 선택한 연결을 확인하세요.' >&2
      exit 1
    }
    if colima status >/dev/null 2>&1; then
      printf '%s\n' '실행 중인 Colima를 유지하고 Docker 연결을 기다립니다.'
    else
      printf '%s\n' '기본 Colima 프로필을 시작합니다. 기존 CPU·메모리 설정을 사용합니다.'
      if ! colima start; then
        printf '%s\n' '[DG_COLIMA_START_FAILED] Colima 시작에 실패했습니다. 기존 가상머신과 모델 캐시는 유지됩니다.' >&2
        exit 1
      fi
    fi
    wait_colima_docker
    printf '%s\n' 'Colima와 Docker 연결을 확인했습니다.'
    ;;
  configure-colima)
    command -v colima >/dev/null 2>&1 || { printf '%s\n' 'Colima가 필요합니다.' >&2; exit 1; }
    [ "$#" -eq 3 ] || { printf '%s\n' 'CPU 개수와 메모리(GiB)를 입력하세요.' >&2; exit 1; }
    cpus=$2
    memory_gib=$3
    case "$cpus:$memory_gib" in *[!0-9:]*|:*|*:) printf '%s\n' 'CPU와 메모리는 정수여야 합니다.' >&2; exit 1;; esac
    [ "$cpus" -ge 1 ] && [ "$cpus" -le 128 ] && [ "$memory_gib" -ge 1 ] && [ "$memory_gib" -le 1024 ] || { printf '%s\n' 'CPU 또는 메모리 값이 범위를 벗어났습니다.' >&2; exit 1; }
    host_memory=$(sysctl -n hw.memsize 2>/dev/null) || { printf '%s\n' 'Mac 메모리를 확인할 수 없습니다.' >&2; exit 1; }
    case "$host_memory" in ''|*[!0-9]*) printf '%s\n' 'Mac 메모리를 확인할 수 없습니다.' >&2; exit 1;; esac
    [ "$((memory_gib * 1073741824))" -lt "$host_memory" ] || { printf '%s\n' 'Mac 전체 메모리보다 작은 값을 입력하세요.' >&2; exit 1; }
    printf '기본 Colima 프로필에 CPU %s개, 메모리 %s GiB를 적용합니다.\n' "$cpus" "$memory_gib"
    if colima status >/dev/null 2>&1; then colima stop; fi
    colima start --cpu "$cpus" --memory "$memory_gib"
    colima list --json
    ;;
  install)
    command -v curl >/dev/null 2>&1 || { printf '%s\n' 'curl이 필요합니다.' >&2; exit 1; }
    command -v python3 >/dev/null 2>&1 || { printf '%s\n' 'Python 3.10 이상이 필요합니다.' >&2; exit 1; }
    printf '%s\n' '공식 vllm-sr 개발 채널 설치 프로그램을 다운로드합니다.'
    tmp=$(mktemp "${TMPDIR:-/tmp}/decision-gateway-installer.XXXXXXXX")
    trap 'rm -f "$tmp"' EXIT HUP INT TERM
    curl -fsSL https://vllm-sr.ai/install.sh -o "$tmp"
    bash "$tmp" --channel dev --no-launch
    ;;
  start|status|stop|delete)
    command -v vllm-sr >/dev/null 2>&1 || { printf '%s\n' 'vllm-sr을 찾을 수 없습니다. ./scripts/macos/model.sh install 실행 후 새 터미널을 여세요.' >&2; exit 1; }
    mkdir -p "$state_root" "$workspace"
    export XDG_STATE_HOME="$state_root"
    cd "$workspace"
    case "$1" in
      start)
        case "$model_id" in
          vllm-sr/Vela-2.0-0.8B) printf '%s\n' 'Vela-2.0-0.8B: CPU에서는 요청마다 수초가 걸릴 수 있습니다.' ;;
        esac
        check_container_memory
        printf '모델 저장 위치: %s\n' "$state_root/vllm-sr/engine/$model_dir/models"
        printf '%s\n' '모델 준비 제한시간: 최대 2시간. 다운로드와 CPU 로딩 상태를 확인하세요.'
        export VLLM_SRUN_READY_TIMEOUT=2h
        exec vllm-sr serve "$model_id" --engine --platform cpu --startup-timeout 7500 --recipe-env VLLM_SRUN_READY_TIMEOUT ;;
      status) check_container_connection; exec vllm-sr status ;;
      stop) exec vllm-sr stop ;;
      delete)
        cache="$state_root/vllm-sr/engine/$model_dir/models"
        [ ! -L "$model_root" ] && [ ! -L "$state_root" ] && [ ! -L "$state_root/vllm-sr" ] && [ ! -L "$state_root/vllm-sr/engine" ] && [ ! -L "$(dirname "$cache")" ] && [ ! -L "$cache" ] || { printf '%s\n' '심볼릭 링크가 포함된 저장 위치는 삭제할 수 없습니다.' >&2; exit 1; }
        check_container_connection || { printf '%s\n' '실행 중인 모델 여부를 확인하지 못해 삭제하지 않았습니다.' >&2; exit 1; }
        running=$("$runtime" ps --filter 'name=^/vllm-sr-router-container$' --format '{{.Names}}') || { printf '%s\n' '실행 중인 모델을 확인하지 못했습니다.' >&2; exit 1; }
        [ -z "$running" ] || { printf '%s\n' '실행 중인 모델을 먼저 종료한 뒤 삭제하세요.' >&2; exit 1; }
        if [ -d "$cache" ]; then rm -rf -- "$cache"; printf '모델 캐시 삭제 완료: %s\n' "$cache"; else printf '%s\n' '삭제할 모델 캐시가 없습니다.'; fi
        ;;
    esac
    ;;
  *) printf '%s\n' '사용법: ./scripts/macos/model.sh {install|prepare-start|start|status|stop|delete|start-colima|configure-colima}' ; exit 1 ;;
esac
