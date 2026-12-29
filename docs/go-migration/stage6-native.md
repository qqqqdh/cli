# Go 독립판 시험 설치

### 개발 검사

저장소 루트에서 `npm ci --ignore-scripts`와 `npm run build:core`를 마친 뒤 실행한다.

| 명령 | 검사 범위 |
| --- | --- |
| `npm run test:qa` | Go 실행기가 임시 홈과 프로젝트를 만들고 11개 사례를 판정한다. `npm run test:qa -- QA-09`로 하나만 실행할 수 있다. 결과는 `qa-repro/results.json`에 저장한다. |
| `go run ./scripts chat-test .` | 기존 JS 터미널 이벤트를 수집하고 화면과 암호화 이력을 Go로 검사한다. `--inline`, `--escape`를 지원한다. |
| `go run ./scripts nav17` | Go 파일 2,501개에서 정확한 심벌을 찾고 TypeScript 정의와 참조를 검사한다. 선택 의존성인 언어 서버가 필요하다. |
| `go run ./scripts verify-wheel . PATH` 및 `verify-shell . PATH` | PATH는 @xterm/headless 설치 폴더다. 기존 화면에서 휠 이동과 Windows 셸 승인 횟수를 확인한다. |
| `go run ./scripts isolation-check` | 빌드한 CLI로 Docker 격리를 실행하고 UID, 파일 접근, 쓰기 거부와 네트워크를 검사한다. |
| `go run ./scripts compare` | 인증된 외부 CLI 세 종류와 Ollacode 대화 경로로 같은 문제를 풀어 응답을 비교한다. |
| `go run ./scripts claude-evaluation` | 합성 화면과 시험 요약을 마스킹한 후 Claude에 전송한다. 기존 보고서는 덮어쓰지 않는다. |
| `go run ./scripts field SOURCE ROOT` | 외부 모델이 새 복제본에 변경을 적용한다. 전송과 적용을 허용한 합성 x/net 또는 x/tools 시험 저장소만 사용한다. |
| `go run ./scripts check-field ROOT` | 위 복제본의 세 패키지에 경계 검사를 추가하고 실행한다. |

기준판 API와 터미널 이벤트를 호출하는 어댑터, JS 회귀 시험 및 Node 컨테이너 안에서 실행하는 격리 시험 파일은 Node.js가 필요하다.

### npm 명령과 Go 실행 파일

소스에서 `go run ./scripts`를 실행한 뒤 `npm start -- --help`로 확인한다. 로컬 빌드 경로는 모든 운영체제에서 `bin/ollacode.exe`로 통일한다. `npm run release:check`는 `dist/{win32,darwin,linux}-{x64,arm64}/`에 각각 설치 파일을 만든다. 환경과 일치하는 폴더의 tgz를 선택한다. 설치된 `ollacode`는 Go 바이너리로 바로 연결되며 실행 중 Node.js가 필요 없다. 다른 플랫폼의 패키지는 npm이 설치 전에 거부한다.

대화형 터미널에서는 인수 없이 채팅을 시작한다. 단발 요청에 파일 내용을 전달할 때는 `--file`로 명시한다. JS 도구 호출 루프를 사용하는 이전 동작은 비교용 `test/legacy.mjs`에 남겨 두며 npm 패키지에 포함하지 않는다.

Windows에서는 일반 `go build -o bin/ollacode.exe ./cmd/ollacode-agent-preview`도 입력 버퍼를 독립적으로 소유하는 VT 입력 경로를 사용한다. 임시 모듈 사본이나 별도 패치가 필요 없다. UI 재현은 `go build -o ui-check/preview.exe ./cmd/ollacode-ui-preview` 후 `go test -v -count=1 ./ui-check -args -replay full`로 실행한다. full 대신 load는 CPU 부하, paste와 cli는 프리뷰와 실제 CLI의 장문 붙여넣기를 검사한다. 프레임별 응답 확인을 켠 모의 출력 검사는 화면 누락을 검출하며 실제 모델의 출력 속도를 측정하지 않는다.

`npm test`는 Go 실행 파일과 Go 회귀 테스트를 실행한다. `npm run test:legacy`는 구 JS API 전용 테스트를 보존한다. `npm run verify`는 양쪽과 Go 성능·장시간 검사를 실행한다. 차등 검사에서 Node는 JS 모듈과 시나리오 콜백을 호출하며 Go가 격리·분배·스냅샷·비교를 담당한다.

`go run ./scripts pack`은 Go만 사용해 압축 파일과 체크섬을 만든다. `go run ./scripts release`는 추가로 현재 플랫폼에서 npm 설치를 검증한다. `go run ./test/diff`는 기존 JS 동작과 비교하며 Node와 npm ci로 준비한 의존성이 필요하다.

차등 검사의 시나리오 준비, 승인 응답과 실행 제어는 Go가 담당한다. 외부 CLI 13개 사례는 설치된 모델을 호출하지 않고 같은 기록을 기준판 JS와 후보판 Go `provider.Client.Chat`에 재생한다. `test/diff/testdata/api.mjs`는 기존 JS API를 호출하는 연결부다.

### 격리 설치

격리한 사용자 홈에서만 시험한다. 기존 npm 설치, PATH, 자동 시작 설정을 바꾸지 않는다. `update status`와 `update check --base-version`은 기존 업데이트 채널 조회용이다.

## 시험 배포물

배포 폴더에 `ollacode.exe`(Unix는 `ollacode`), `manifest.json`, `manifest.sig`를 둔다. 예를 들어 Windows amd64 시험판은 다음처럼 빌드한다.

```powershell
go build -ldflags "-X main.version=3.0.0" -o v3/ollacode.exe ./cmd/ollacode-agent-preview
```

manifest에 문자열 필드 `version`, `os`, `arch`, `sha256`을 넣는다. 버전은 실행 파일과 같은 숫자 세 자리 형식(예: 3.0.0), 플랫폼은 GOOS와 GOARCH, 해시는 파일 전체의 SHA-256 소문자 16진수다. manifest 원본 바이트에 Ed25519 서명 후 표준 base64로 저장한다. 최초 설치용 PKIX PEM 공개키는 별도의 신뢰할 수 있는 경로에서 확인한다. 배포물 안의 키를 그대로 신뢰하면 서명 검증으로 출처를 보장할 수 없다.

## 실행 순서

설치 폴더 밖에 신뢰하는 Go 미리보기 실행 파일을 보관한다. 대상 프로젝트에서 실행 중인 대화와 큐 워커를 종료한 뒤 이 외부 파일로 실행한다. 현재 프로젝트의 유휴 서비스는 실행 중인 상태로 둘 수 있다.

기존 npm 2.0.22 사용자는 첫 설치 시 아래 명령을 사용한다. 마지막 인수는 기존 패키지의 package.json이 들어 있는 폴더다. npm 전역 설치 경로는 시스템마다 다르다.

```powershell
./dist/ollacode-agent-preview.exe update migrate ./v3 ./trusted.pem ./node_modules/ollama-agent-cli
```

기존 설치 폴더의 패키지 이름과 버전, 실행 스크립트가 있는지 검사한다. 기존 스크립트는 실행하지 않는다. 같은 사용자 홈에서 설정과 현재 프로젝트의 세션·예약을 읽고 읽을 수 있는 세션 수와 복구 가능한 예약 기록 수를 표시한다. 예약을 자동 실행하지 않는다. 기존 npm 명령, PATH, 로그인 자동 시작 항목은 유지된다. 전환 후에는 새 실행 파일의 절대 경로를 사용한다. 예를 들어 Windows에서는 `& "$env:USERPROFILE/.ollacode/native-preview/ollacode.exe" --version`으로 확인한다.

신규 사용자는 아래 첫 줄로 설치한다. migrate를 마쳤다면 두 번째 줄부터 사용한다.

```powershell
./dist/ollacode-agent-preview.exe update install ./v3 ./trusted.pem
./dist/ollacode-agent-preview.exe update native-status
./dist/ollacode-agent-preview.exe update upgrade ./v3.1
./dist/ollacode-agent-preview.exe update rollback
```

설치 위치는 `~/.ollacode/native-preview`다. 동일 홈의 실행 잠금이 잡혀 있으면 교체하지 않는다. 새 버전은 최초 고정한 공개키로 검사한다. 교체 전후에 `--version`을 실행하고 실패하면 기존 활성 버전의 검증된 보관본으로 복원을 시도한다. 이전 버전으로 돌아가면 방금 사용하던 버전이 이전 버전 자리에 들어간다.

교체 중 종료되거나 설치 파일이 손상되면 원래 프로젝트에서 외부 실행 파일로 `update recover`를 실행한다. 마지막으로 확정된 버전으로 복원하며, 첫 설치 중단 시에만 대기 중이던 버전을 사용한다. `install.json`과 해시 이름의 `.bin` 보관본이 필요하다. 서비스 재시작 기록(`restart-service`)이 남아 있으면 프로젝트가 일치할 때만 서비스를 자동으로 다시 시작한다. 복원 후 서비스 상태를 확인한다.

## 백업과 서비스

설치·이전·업데이트·롤백·복구 전에 `native-preview/backups/<UUID>/`에 기존 config.json과 sessions, recovery, vault, queue, service 디렉터리를 복사한다. 서비스 pid와 stop 파일은 제외한다. 백업 실패 시 교체하지 않는다. `complete` 파일이 있는 백업만 사용한다. 설정과 암호화 키가 포함되므로 백업 폴더를 외부에 공유하지 않는다. 자동 삭제하지 않으므로 보관 공간을 확인한다.

수동 복원 시 워커와 CLI를 모두 종료하고 현재 데이터를 별도 보관한다. 같은 사용자 계정과 원래 경로에서 필요한 파일을 선별해 복원한다. 암호화한 세션과 예약에는 해당 백업의 키가 필요하다. 바이너리 롤백은 사용자 데이터를 덮어쓰지 않는다.

현재 프로젝트에 진행·대기 작업이 있으면 실행 중인 서비스를 중지하지 않고 전환을 보류한다. 유휴 서비스에는 정상 종료를 요청하고 교체 후 새 실행 파일로 다시 시작한다. 서비스 시작 실패 시 이전 Go 버전이 있으면 복원과 재시작을 시도한다. 첫 이전에는 외부 Go 도우미로 서비스 시작을 시도한다. 중간에 프로세스를 강제 종료했다면 복구 후 서비스 상태를 직접 확인한다.

## 설치한 명령에서 업데이트

설치한 Go 실행 파일로 `update upgrade ./v3.1` 또는 `update rollback`을 직접 실행할 수 있다. Windows에서는 실행 중인 기존 파일을 검증된 해시 보관 경로로 옮긴 뒤 새 파일을 배치한다. 그 사이에 종료되면 별도로 보관한 실행 파일에서 `update recover`를 사용한다.

서명된 정식 릴리스가 게시된 경우 `update upgrade --github 3.1.0`처럼 상위 버전을 명시한다. 예시 버전의 게시 여부는 보장하지 않는다. 최초 설치에서 고정한 공개키를 유지하며 `policies.ollama.network`가 false이면 이 다운로드를 차단한다. 이 설정은 다른 네트워크 기능 전체를 차단하지 않는다.

GitHub qqqqdh/cli의 태그 `v3.1.0`에서 `ollacode-<GOOS>-<GOARCH>.json`과 같은 이름의 `.sig`를 확인한 뒤 확장자가 없는 실행 파일(Windows는 `.exe`)을 받는다. 로컬 묶음과 같은 서명 형식이며 실행 파일은 128 MiB 이하로 제한한다. 서명, 대상, 버전 및 SHA-256 검사에 실패하면 설치하지 않는다.

검사는 `go test -count=1 ./internal/update ./cmd/ollacode-agent-preview`로 실행한다. 다운로드 검사는 모의 응답을 사용한다. 실제 배포 키 발급과 전역 명령 교체는 포함하지 않는다.
