# 3.4단계 백그라운드 팀 서비스와 자동 시작

2026-12-23 · Windows x64 · Go 1.26.0 · Node 24.21.0
[큐 이전](stage3.4-queue.md) 커밋 `2379d6e`의 실행 후보에 서비스 명령을 추가했다.
`src/service.js`와 `src/autostart.js`는 기준 태그 `local-2.0.22`와 같다.
설치된 CLI와 REPL은 계속 JS를 사용한다.

## 동작

```powershell
go build -o dist/ollacode-queue-preview.exe ./cmd/ollacode-queue-preview
.\dist\ollacode-queue-preview.exe service status
```

- `service submit A | B | C`는 세 작업을 한 문자열로 받는다. 셸에서는 전체 작업 문자열을 따옴표로 감싼다.
  `show ID`, `send ID 지시`, `cancel ID`, `retry ID`는 기존 프로젝트 저장 경로를 공유한다.
- `service start`는 별도 프로세스에서 대기 중인 작업을 처리한다. 기본 홈에서는 실제 모델 호출 및 Git 워크트리 생성이 가능하다.
  `stop`은 현재 작업이 끝난 뒤 종료한다. 유휴 제한은 30분이다.
- PID를 등록하고 정리할 때 Windows는 LockFileEx, Linux와 macOS는 flock을 사용한다.
  서비스 워커가 기존 작업 JSON의 단일 작성자이고, 명령은 후속 지시와 취소 요청을 별도 파일로 전달한다.
  기존 JS와 Go를 동시에 기동하거나 별도 CLI에서 같은 Git 저장소의 패치를 동시에 쓰는 상황은 별도 검증 대상이다.
- Go의 `team.Start`가 준비한 워크트리 경로에서 팀 ID를 구해 첫 모델 호출 전에 저장한다.
  배정 전 중단된 작업은 한 번만 자동 복구한다. 이미 배정된 팀은 기존 결과를 보존한다.
  적용 대기 상태면 검토 완료로 복구하며, 중단 전 취소 요청이 있으면 취소가 우선한다.
  검토 결과를 사용자 작업 폴더에 자동 적용하지 않는다.
- `service autostart on|off|status`는 프로젝트별 로그인 항목을 다룬다.
  등록 문자열은 Go 실행 파일과 `service-login`, 절대 경로, 프로젝트 키로 구성한다.
  기존 JS 등록 등 내용이 다른 파일이나 링크는 거부한다. 경로와 키가 맞아야 서버를 시작한다.

## 검증

| 입력 또는 조건 | 결과 |
| --- | --- |
| Go 제출 후 JS 실행, JS 제출·취소 후 Go 실행 | 양쪽 status와 show 출력 일치 |
| 임시 Git 저장소와 모의 모델, 한 공급자 실패 | 후속 지시 전달, 1회 재배정, 세 변경 통합과 검토 완료, 원래 작업 폴더 보존 |
| 워커 강제 종료 후 재기동 | 팀 ID와 작업을 보존하고 중복 편집 방지 |
| 편집 중 취소와 격리 모드 변경 | 각각 취소 및 실행 전 거부 |
| 손상된 팀 ID·격리 모드·작업 ID | 자동 복구와 재시도에서 제외하고 원본 보존 |
| 세 OS의 등록 파일 생성과 해제 | 임시 경로에서 확인, 사용자 변경 파일 보존 |
| Windows exe에서 빈 PATH, 임시 HOME·USERPROFILE·APPDATA | 등록과 해제, service-login 호출, PID 중복 방지, 취소, 종료 통과 |

```powershell
node scripts/restart-test.js
go vet ./internal/service ./internal/proc ./cmd/ollacode-queue-preview
go test -count=1 ./internal/service ./internal/proc ./cmd/ollacode-queue-preview
go test -race -count=2 ./internal/service ./cmd/ollacode-queue-preview
```

위 검사는 통과했다. 경합 검사는 MSYS2 UCRT64 GCC와 영문 임시 경로에서 수행했다.
Linux amd64, macOS arm64는 교차 빌드만 확인했다. 실제 OS 로그인, 실계정과 외부 모델,
모든 진행 로그의 문구 일치, 전체 회귀 검사 및 공식 QA는 미검증이다.
Docker 격리 실행, 업데이트, 제품 연결과 배포는 이번 범위에 포함하지 않았다.
