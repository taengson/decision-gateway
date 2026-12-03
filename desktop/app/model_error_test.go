package main

import (
	"strings"
	"testing"
)

func TestModelFailureReportsFinalStage(t *testing.T) {
	early := "Colima의 Docker에 연결할 수 없습니다.\nColima와 Docker 연결을 확인했습니다.\n"
	for _, tc := range []struct{ output, want string }{
		{early + "VLLM_SRUN_READY_TIMEOUT", "모델이 제한시간"},
		{early + "[DG_COLIMA_START_FAILED]", "가상머신을 시작하지"},
		{early + "[DG_COLIMA_DOCKER_NOT_READY]", "아직 준비되지"},
		{early + "[DG_DOCKER_CONTEXT_CHANGED]", "준비 중 변경"},
	} {
		if got := modelErrorSummary("prepare-start", tc.output); !strings.Contains(got, tc.want) {
			t.Fatalf("wrong summary %q for %q", got, tc.output)
		}
	}
}
