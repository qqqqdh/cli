# 3.1단계 중 먼저 옮긴 부분

- 날짜: 2026-12-22 · 환경: Windows 11 x64, Go 1.26.0
- 범위: Claude·Codex·Antigravity CLI의 인자 구성, 출력 해석, 지속 세션, 모델과 추론 수준 선택
- 상태: **Go 패키지와 검사만 있음. 3.1단계 완료가 아니며 제품 경로는 아직 JS를 씁니다.**

프로세스 실행은 1단계의 `internal/proc` 몫이라 `Client.Start` 함수로만 받습니다. `src`, `go.mod`, `internal/core`·`tools`·`permission`·`proc`·`ui`·`preview`는 바꾸지 않았습니다.

## 패키지

새 패키지는 `internal/provider` 하나이고, `internal/jscompat`에 `StripVT`를 추가했습니다.

| 파일 | 옮긴 JS | 시작점 |
| --- | --- | --- |
| `command.go` | providers의 `executable`·`invocation`, runtime의 `containerCommand`·`missingFlags`, readOnlyCodex | `Executable`, `Invocation`, `Container`, `MissingFlags` |
| `client.go` | providers의 `runCli`·`cliChat`, runtime의 `checkLaunch` | `Client.Run`, `Client.Chat` |
| `live.go` | live, editSession | `Client.Live`, `NewSession` |
| `catalog.go` | modelCatalog | `Client.Catalog`, `Choose` |

- `Chat`은 `internal/ollama`와 같은 모양의 응답 하나를 돌려줍니다. 도구 호출은 제안일 뿐이며 이름·인수·권한은 호출한 쪽이 검사합니다.
- 사용자 정책, 비밀값 가리기, 예산 예약은 프로그램을 띄우기 전에 적용합니다.
- 응답이 나오기 전에 `ErrEnded`로 끝난 요청은 한 번 다시 시도할 수 있습니다. 재시도 자체는 에이전트 루프의 일입니다.

## `proc` 연결에 필요한 것

`provider.Process` 인터페이스가 조건입니다. 2026-12-22 현재 `proc.Run`은 끝난 뒤 출력을 모아 주므로 아래 기능이 더 필요합니다.

1. stdout을 나오는 대로 읽기
2. 실행 중 stdin에 여러 번 쓰고, 원하는 때에 닫기
3. stderr를 받은 `io.Writer`로 보내고, `Wait`가 돌아오기 전에 모두 쓰기
4. `Stop`으로 자식까지 종료하기. 여러 번 불러도 안전해야 함

검사용 구현은 `provider_test.go`의 `process`에 있습니다. 직접 띄운 프로그램만 종료하므로 제품에는 쓰지 않습니다.

## 검사 결과 (Windows)

같은 입력을 2.0.22의 JS 모듈과 Go에 넣어 비교했습니다. 가짜 CLI가 받은 인자, 작업 폴더, 표준 입력까지 비교하며, 아래에 적은 차이 말고는 0입니다.

| 검사 | 규모 |
| --- | --- |
| 0단계의 CLI 출력 예제와 추가 상황 | 26건. 성공·오류·취소·비정상 종료·긴 진단·권한 3종 |
| 지속 세션 | CLI마다 질문 10개. 재사용, 오류 뒤 재시작, 취소, 도구 요청 거절 |
| 이어지는 대화에서 새 메시지만 보내기 | 8회 |
| 명령 인자, Docker 인자, 필수 옵션 | 모든 접근 권한과 추론 수준 조합 |
| 답변 스트림 / 제어 문자 제거 / 응답 해석 | 3,000 / 6,000 / 2,500건 |
| 모델 목록 / 선택 | 600 / 2,400건 |

- 코드를 일부러 고장 낸 8가지 중 7가지를 검사가 잡았습니다. 나머지 하나는 결과에 영향이 없는 조건이라 지웠습니다.
- 정책 차단, 예산 초과, 시간 초과, 응답 중 닫기는 Go 테스트로만 확인했습니다.
- 이 컴퓨터에 설치된 세 CLI에서 필수 옵션과 모델 목록을 읽었습니다(Codex 9개, Claude 10개, Antigravity 8개). `OLLACODE_REAL_CLI=1 go test -run Installed ./internal/provider`로 다시 할 수 있습니다.

## 2.0.22와 다른 점

| 상황 | 2.0.22 | Go |
| --- | --- | --- |
| 응답에 U+2028이 그대로 들어 있음 | 줄로 나뉘어 해석에 실패 | 정상 처리 |
| 이모지 반쪽만 도착 | 반쪽을 먼저 표시 | 나머지가 올 때까지 기다림 |
| npm으로 설치한 CLI | Ollacode를 실행한 Node 사용 | PATH의 `node.exe` 사용. 없으면 안내 |
| 시간 초과, 해석할 수 없는 출력 | Node의 영어 오류 | 한국어 안내 |
| 알 수 없는 접근 권한 값 | 읽기 권한으로 처리 | 거절 |
| 터미널 제어 문자 제거 | 실행한 Node의 규칙. 24.19와 24.21이 서로 다름 | Node 버전과 관계없이 24.21의 규칙 |

## 남은 일

- `internal/proc`과 연결하고 프로세스 트리 종료 확인
- **실제 모델에 질문하는 검사.** 로그인한 계정의 사용량을 쓰므로 하지 않음. 3.1단계 완료 기준임
- `/model` 화면과 선택 저장(`SaveModelChoice`) 연결, 재시작 뒤 같은 설정인지 확인
- `doctor --compat`의 버전 비교와 시작 점검 화면
- Docker 격리는 인자만 비교함. 실제 컨테이너는 실행하지 않음
- macOS·Linux: 컴파일 검사만 통과. 실행하지 않음
