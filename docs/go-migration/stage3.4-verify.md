# 3.4단계 JavaScript 검증과 Docker 격리 실행

2026-12-23 · Windows x64 · Go 1.26.0 · Node 24.21.0 · Docker Engine 29.5.3

[서비스 이전](stage3.4-service.md) 커밋 `90d8104`에서 이어서
`src/verify.js`와 `src/isolate.js`를 `internal/team/verify`에 옮겼다.
두 JS 파일은 `local-2.0.22` 태그와 동일하다. 기존 CLI와 설치본은 유지한다.

## 별도 실행 후보

```powershell
go build -o dist/ollacode-queue-preview.exe ./cmd/ollacode-queue-preview
$node = (Get-Command node -CommandType Application).Source
.\dist\ollacode-queue-preview.exe verify --node $node .\check.cjs
.\dist\ollacode-queue-preview.exe isolate scripts/isolation-check.mjs
```

첫 번째 검증 예시는 신뢰하는 `check.cjs` 파일이 있는 프로젝트에서 사용한다.
Node는 절대 경로를 명시하고 프로젝트 읽기만 허용하는 옵션으로 시작한다.
환경에는 PATH와 SystemRoot만 전달한다. Node 권한 모드는 신뢰할 수 없는 코드를 격리하는 용도로 사용하지 않는다.

`isolate`는 프로젝트에 설치된 Node를 사용하지 않는다. Git이 추적하는 파일의 현재 내용을
256 MiB 이내에서 복사한다. 숨김 경로, node_modules, 자격 증명 및 키 파일 패턴은 제외하고
링크와 제한 경로는 거부한다. 복사본만 읽기 전용으로 마운트한다.
원본에 고정된 다음 이미지가 로컬에 있어야 한다.

```text
node:24-bookworm-slim@sha256:57701ab7c5e907b8a28c043c4ae5dad66156fc2016bc05602f07d688cf2c0202
```

검증 도중에는 이미지를 내려받지 않는다. Docker가 없거나 실행에 실패하면 호스트에서 대신 실행하지 않는다.
두 명령은 단일 검사를 수행한다. 성공하면 PASS와 종료 코드 0, 테스트 실패 시 FAIL과 종료 코드 1을 반환한다.
실행 오류는 표준 오류로 전달한다.

## 패키지 동작

- `verify.Loop`은 호출자가 제공한 수정 함수로 최대 두 번 재시도한다.
  수정 전후 검증 파일의 내용이 달라지면 중단한다. 검증 오류나 취소는 수정 요청으로 처리하지 않는다.
  제품의 `/team verify`, `/team isolated` 승인 및 모델 수정·재검토 절차는 아직 JS를 사용한다.
- Git, Node, Docker 실행은 기존 `proc.Start`를 사용한다. 표준 출력과 표준 오류에 각각
  Git 8 MiB, Node 512000바이트, Docker 1 MiB 상한을 적용한다. 제한 시간은 각각 30초, 30초, 60초다.
  Docker의 시간·출력 초과와 취소 시 별도 5초 제한으로 해당 컨테이너 제거를 시도한다.

## 검증 기록

| 입력 | 확인 결과 |
| --- | --- |
| 실제 Node 테스트에서 값 1을 2로 수정 | 한 번 수정 후 통과 |
| 반복 실패, 검증 파일 변경, 실행 중 취소 | 최대 세 번 검사, 파일 변경 시 재실행 거부, 취소 시 종료 |
| 프로젝트 밖 읽기·쓰기, 추가 환경 변수, 출력 초과 | 읽기·쓰기 거부, 시험 변수 미전달, 출력 초과 시 종료 |
| JS 원본과 Go 비교 | Node 성공·실패 로그 및 Docker 실행 인자 일치 |
| 임시 Git 프로젝트의 원본 isolation-check.mjs | 실제 컨테이너 UID 65534, 프로젝트 쓰기 거부, 내부 네트워크만 존재 |
| 실제 Docker에서 테스트 실패 후 수정 | 민감 파일과 미추적 파일 제외, 실패 로그 마스킹, 새 복사본에서 통과 |
| 실행 중인 Docker 검사 취소 | 해당 컨테이너가 종료 후 목록에서도 사라짐 |
| Docker 기동 불가 및 출력 초과 모의 검사 | 호스트 대체 실행 없음, 출력 초과 시 제거 요청 |
| Linux amd64와 macOS arm64 | 교차 빌드 통과. 해당 OS에서 실행하지 않음 |

일반 검사에서는 실제 컨테이너 검사를 건너뛴다. 고정 이미지가 있는 로컬 엔진에서 아래처럼 재현한다.
Windows 검사에서는 임시 홈에서도 로컬 엔진을 찾도록 DOCKER_HOST에 Docker Desktop의 로컬 파이프를 지정했다.

```powershell
$env:OLLACODE_TEST_DOCKER = '1'
go vet ./internal/team/verify ./cmd/ollacode-queue-preview
go test -count=1 ./internal/team/... ./internal/proc ./internal/permission ./internal/service ./cmd/ollacode-queue-preview
go test -race -count=2 ./internal/team/verify ./cmd/ollacode-queue-preview
```

위 검사는 통과했다. 전체 제품 회귀 검사와 독립 QA, 업데이트 기능 및 배포는 이번 범위에서 제외했다.
