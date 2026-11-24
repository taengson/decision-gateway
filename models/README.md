# 로컬 모델 보관 공간

이 디렉터리는 로컬 모델 파일을 보관하기 위한 공간입니다. 이 README를 제외한 파일은 Git에 포함되지 않습니다.

`scripts/macos/model.sh`는 vllm-sr의 상태와 모델 캐시를 이 폴더의 `runtime-state` 아래에 저장하도록 설정합니다. Sol-2B 캐시는 `runtime-state/vllm-sr/engine/vllm-sr--Decision-1.0-Sol-2B/models`에 저장됩니다. 런타임 이미지는 Docker 또는 Podman 저장소에서 별도로 관리됩니다.

GUI의 모델 삭제 또는 `./scripts/macos/model.sh delete`는 런타임 종료가 성공한 뒤 Sol-2B 캐시만 삭제합니다. 기존 기본 위치에 다운로드한 모델은 이동하거나 삭제하지 않습니다. 런타임 버전 변경에 따라 저장 구조가 바뀔 수 있으므로 실제 다운로드 위치를 확인하세요.

모델을 내려받아 사용할 때는 해당 모델과 런타임의 라이선스를 각각 확인하세요.
