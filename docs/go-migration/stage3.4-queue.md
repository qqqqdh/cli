# 3.4단계 백그라운드 검토 큐

2026-12-23 · Windows x64 · Go 1.26.0 · Node 24.21.0 (비교 검사)
기준 커밋은 `59eb0b9083bde7668deb6cdb89d4dd9eaa583023`이다.
`src/queue.js`는 `local-2.0.22` 태그와 동일하다.

## 적용 범위

`internal/service.Queue`와 별도 실행 후보 `cmd/ollacode-queue-preview`에서
`queue add 요청`, `queue list`, `queue show ID`, `queue cancel ID`, `queue resume ID` 및
내부 명령 `queue-worker ID`를 처리한다. 기존 CLI와 REPL은 JS를 계속 사용한다.
`/pending`의 대화 예약과 이 큐는 별개다.

```powershell
go build -o dist/ollacode-queue-preview.exe ./cmd/ollacode-queue-preview
.\dist\ollacode-queue-preview.exe queue list
```

기본 홈에서 실행하면 기존 큐 기록을 공유한다. add와 resume은 실제 모델을 호출할 수 있다.
검사에서는 임시 홈과 임시 프로젝트를 사용한다.

## 저장과 복구

- 기존 프로젝트 키와 JSON 형식, 보고서 순서, 미지의 필드를 보존한다.
  모델과 추론 설정, 토큰 예산은 제출 시 저장하고 재개 시 그대로 사용한다.
- Go 워커의 작업 점유와 재개는 같은 작업의 `.lock` 파일을 잠근 상태에서 다시 읽어 결정한다.
  Windows는 LockFileEx, Linux와 macOS는 flock을 쓴다. JSON은 교체되므로 잠금 파일을 별도로 유지한다.
  JS 시작 절차와 호환되도록 `.launch`도 사용한다. 기존 JS 워커는 Go의 `.lock`을 확인하지 않으므로
  같은 작업에 양쪽 워커를 동시에 수동 실행하는 경우까지 상호 배제를 보장하지 않는다.
- 워커는 세 공급자에 읽기 전용 검토를 요청한다. 결과가 도착할 때마다 한 곳에서 원자적으로 저장한다.
  죽은 PID의 진행 작업과 30초를 초과한 대기 작업은 조회할 때 중단으로 표시한다.
  원본 JSON은 재개하기 전까지 바꾸지 않는다.
- `proc.StartQueueWorker`는 현재 실행 파일의 큐 워커만 별도로 시작한다.
  모델 프로세스는 기존 provider 및 proc의 권한과 종료 절차를 따른다.

## 재현과 검증

| 입력 또는 상황 | 확인한 결과 |
| --- | --- |
| 하나만 실패한 뒤 재개 | 성공한 두 보고서를 보존하고 하나만 재실행해 총 네 번 호출 |
| 시작 전 취소 | 모델 호출 0회, 세 공급자별 취소 메시지와 표시 순서가 JS와 동일 |
| 두 워커의 동시 점유, 실행 중 취소, 8개 동시 재개 | 한 워커만 점유, 완료된 보고서 한 개 보존, 재개 한 번 |
| 임시 자식 워커가 첫 결과를 저장한 뒤 강제 종료 | 중단 1/3 표시 후 남은 두 공급자만 실행 |
| JS에서 생성하고 Go에서 재개, Go에서 생성하고 JS에서 처리 | list 및 show 문자열 일치 |
| 잘못된 ID, 손상 JSON, 실행 중인 PID의 오래된 시작 잠금 | 거부 및 원본 보존 |
| 실제 Windows exe, 비어 있는 PATH | 부모 종료 후 세 공급자 미설치 오류 기록, 같은 ID로 재개 가능 |

```powershell
go vet ./internal/service ./internal/proc ./cmd/ollacode-queue-preview
go test -count=1 ./internal/service ./internal/proc ./cmd/ollacode-queue-preview
go test -race -count=3 ./internal/service ./cmd/ollacode-queue-preview
```

위 검사를 통과했다. Windows 경합 검사에는 MSYS2 UCRT64 GCC와 영문 임시 경로를 사용했다.
Linux amd64 및 macOS arm64는 교차 빌드만 확인했다.
실제 모델 계정, 다른 OS에서의 실행, 제품 CLI 연결, 전체 회귀와 독립 QA는 미검증이다.
서비스 서버와 자동 시작은 [후속 이전 기록](stage3.4-service.md)에 정리했다. Docker 격리와 업데이트는 별도 이전 대상이다.
