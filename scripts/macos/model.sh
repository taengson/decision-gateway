#!/bin/sh
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
project_dir=$(CDPATH= cd -- "$script_dir/../.." && pwd)
model_root="$project_dir/models"
state_root="$model_root/runtime-state"
workspace="$model_root/workspace"

check_container_memory() {
    runtime=${CONTAINER_RUNTIME:-docker}
    case "$runtime" in
      docker) template='{{.MemTotal}}' ;;
      podman) template='{{.Host.MemTotal}}' ;;
      *) printf '지원하지 않는 컨테이너 런타임입니다: %s\n' "$runtime" >&2; return 1 ;;
    esac
    command -v "$runtime" >/dev/null 2>&1 || { printf '%s 명령을 찾지 못했습니다. 컨테이너 런타임을 설치하고 시작하세요.\n' "$runtime" >&2; return 1; }
    memory=$($runtime info --format "$template" 2>/dev/null) || { printf '%s에 연결할 수 없습니다. 컨테이너 런타임이 실행 중인지 확인하세요.\n' "$runtime" >&2; return 1; }
    case "$memory" in ''|*[!0-9]*) printf '%s 메모리 할당량을 확인할 수 없습니다.\n' "$runtime" >&2; return 1;; esac
    memory_gib=$(awk -v bytes="$memory" 'BEGIN { printf "%.1f", bytes / 1073741824 }')
    printf '컨테이너 런타임: %s · 사용 가능 메모리: %s GiB\n' "$runtime" "$memory_gib"
    # Virtual machines reserve some memory, so an 8 GiB allocation can report less.
    if [ "$memory" -lt 7516192768 ]; then
      printf '%s\n' '모델을 실행하기에 컨테이너 메모리가 부족합니다. CPU 모델 가중치만 약 7.5 GB가 필요합니다.' >&2
      if [ "$runtime" = docker ] && [ "$(docker context show 2>/dev/null || true)" = colima ]; then
        printf '%s\n' 'Colima 메모리를 10 GiB 정도로 늘린 뒤 다시 시도하세요:' '  colima stop' '  colima start --memory 10 --cpu 4' 'Colima를 중지하면 실행 중인 다른 컨테이너도 중지됩니다.' >&2
      else
        printf '%s\n' '컨테이너 런타임에 메모리 10 GiB 정도를 할당한 뒤 다시 시도하세요.' >&2
      fi
      return 1
    fi
}

case "${1:-}" in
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
        check_container_memory
        printf '모델 저장 위치: %s\n' "$state_root/vllm-sr/engine/vllm-sr--Decision-1.0-Sol-2B/models"
        printf '%s\n' '모델 준비 제한시간: 최대 2시간. 다운로드와 CPU 로딩 상태를 확인하세요.'
        export VLLM_SRUN_READY_TIMEOUT=2h
        exec vllm-sr serve vllm-sr/Decision-1.0-Sol-2B --engine --platform cpu --startup-timeout 7500 --recipe-env VLLM_SRUN_READY_TIMEOUT ;;
      status) exec vllm-sr status ;;
      stop) exec vllm-sr stop ;;
      delete)
        cache="$state_root/vllm-sr/engine/vllm-sr--Decision-1.0-Sol-2B/models"
        [ ! -L "$model_root" ] && [ ! -L "$state_root" ] && [ ! -L "$state_root/vllm-sr" ] && [ ! -L "$state_root/vllm-sr/engine" ] && [ ! -L "$(dirname "$cache")" ] && [ ! -L "$cache" ] || { printf '%s\n' '심볼릭 링크가 포함된 저장 위치는 삭제할 수 없습니다.' >&2; exit 1; }
        vllm-sr stop || { printf '%s\n' '런타임 종료를 확인하지 못해 모델을 삭제하지 않았습니다.' >&2; exit 1; }
        if [ -d "$cache" ]; then rm -rf -- "$cache"; printf '모델 캐시 삭제 완료: %s\n' "$cache"; else printf '%s\n' '삭제할 모델 캐시가 없습니다.'; fi
        ;;
    esac
    ;;
  *) printf '%s\n' '사용법: ./scripts/macos/model.sh {install|start|status|stop|delete|configure-colima}' ; exit 1 ;;
esac
