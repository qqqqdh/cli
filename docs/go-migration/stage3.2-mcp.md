# 3.2단계 일부 · MCP 클라이언트, 내장 Duo 서버, 코드 탐색

- 날짜: 2026-12-22 · Windows 11 x64, Go 1.26.0, Node 24.19.0
- 상태: **3.2단계 완료가 아닙니다.** 스트리밍은 `e969a32`, 코드 탐색은 `31e28c8`로 커밋했습니다. 이 커밋에서 빌드한 코어는 QA가 검사한 것과 같습니다. MCP는 `internal/duo`(`529f2df`) 다음 커밋입니다. QA 1차 검사에서 코드 탐색은 통과, MCP 클라이언트는 결함 4건으로 보류였습니다. 고친 뒤 **재검사를 통과했습니다(Windows, 코어 154bfac212740f71).** macOS·Linux 실행과 실제 CLI·모델은 하지 않았습니다. 제품에는 코드 탐색과 MCP 클라이언트를 연결했습니다(아래 "제품 연결", QA 전). 내장 Duo 서버(`duo-mcp`)도 코어가 실행합니다. `/duo` 명령은 아직 JS를 씁니다.
- 새 의존성: `modelcontextprotocol/go-sdk` v1.9.1, `BurntSushi/toml` v1.6.0(Codex 설정 읽기)

## 구현

| 위치 | 내용 |
| --- | --- |
| `internal/mcp` | `src/mcp.js`·`mcpConfig.js` 이전. 지연 시작, 유휴 종료, 도구 목록 저장(2.0.22와 같은 형식), 검색, 직접·라우터 구분, 프리셋, `mcp add` 인수, Claude·Codex·agy 설정 가져오기. stdio·HTTP·SSE |
| `internal/mcp/duo.go` | 내장 Duo MCP 서버(`ServeDuo`)와 내장 서버의 시작 명령(`ResolveBuiltins`) |
| `internal/codenav` | `src/code-nav`를 내부 패키지로 옮김. `ollacode-core code-nav --root <폴더>`로 실행하고 `src/config.js`가 이것을 씁니다. 언어 서버는 `proc.Stream`으로 실행해 중단할 때 하위 프로세스까지 끝냅니다 |
| `internal/proc/stream.go` | 실행 중 읽고 쓰는 프로세스와 트리 종료 |
| `internal/proc/batch_windows.go` | `.cmd`·`.bat` 인수 이스케이프(2.0.22의 cross-spawn 규칙) |
| `internal/provider/start.go` | 외부 CLI를 위 실행기로 시작. 3.1단계의 비교 검사도 이제 이것으로 실행 |

## 연결 방법

```go
mcp.ResolveBuiltins(cfg.Get("mcpServers"), exe, cwd) // 실행 파일에 duo-mcp, code-nav 하위 명령이 필요
m := mcp.New(mcp.Options{CacheDir: ..., Idle: ..., DuoTimeout: mcp.DuoTimeout(cfg), CatalogVersion: mcp.DuoVersion})
m.RegisterAll(ctx, cfg.Get("mcpServers"))
result, err := m.Call(ctx, server, tool, args, progress)
defer m.Close()
```

## 제품 연결 (2026-12-23, 기준 `59eb0b9`)

- 서버 실행, 도구 목록, 호출은 `ollacode-core`가 맡습니다. `src/mcp.js`는 `mcp.status` 알림으로 받은 상태를 화면과 검색에 보여 줍니다. 규약은 `contract/README.md`에 있습니다.
- 권한 판정, 승인, 호출이 `tool.plan`의 `mcp` 계획 하나로 묶입니다. 거부된 호출은 서버를 시작하지 않습니다. 승인 뒤에도 정책을 다시 확인합니다. 계획과 기억한 승인은 서버 정의와 기본 실행 폴더에 묶여, 둘 중 하나가 바뀌면 호출하지 않거나 다시 묻습니다.
- 취소하면 서버에 `notifications/cancelled`를 보냅니다. 서버와 다른 호출은 계속 쓸 수 있습니다. 서버를 시작하던 중이면 시작은 이어지고 호출은 하지 않습니다.
- 코어가 끊기면 진행 중인 호출은 한 번 실패하고 반복하지 않습니다. 다음 호출이 코어와 서버를 다시 시작합니다.
- 비교 기준인 2.0.22의 JS 클라이언트는 `internal/mcp/testdata/mcp-2.0.22.mjs`에 보존했습니다.
- 검사: `test/mcp.test.js`, `internal/core/mcp_test.go`, `contract/examples.json`

### 내장 Duo 서버

- 기본 설정의 `duo`와 `ollacode duo-mcp`가 모두 `ollacode-core duo-mcp --root <폴더>`를 실행합니다. 외부 MCP 클라이언트의 설정은 바꾸지 않아도 됩니다.
- `duo_sprint`가 편집 단계에 들어간 뒤 취소, 연결 끊김, 시간 초과로 끝나면 부분 변경과 diff 확인을 안내합니다. 2.0.22에는 이 안내가 없었습니다. 단계는 서버의 진행 알림으로 압니다. 코어 자체가 죽으면 안내하지 못합니다.
- 전체 제한 시간 초과를 한국어로 알립니다.
- Windows에서 npm으로 설치한 CLI는 PATH의 `node.exe`로 실행합니다. 2.0.22는 Ollacode를 실행한 Node를 썼으므로, PATH에 Node가 없으면 오류로 끝납니다.
- 비교 기준인 2.0.22의 JS 서버는 `internal/mcp/testdata/duo-mcp-2.0.22.mjs`에 보존했습니다. 단계 진행은 제품의 `src/duo.js`(`/duo` 명령)를 그대로 부릅니다.
- 검사: `test/duo-mcp.test.js`, `TestStoppedSprintTellsAboutItsEdits`, `TestDuoTimeLimit`, `TestDuoServersMatch`

## 개발 검사 (Windows)

| 검사 | 결과 |
| --- | --- |
| 2.0.22와 비교: 설정, 도구 목록, 검색, 호출, 환경 변수, 저장 파일 양방향, 배치 파일 인수 | 통과 |
| stdio·HTTP·SSE 연결과 취소, 죽은 서버 재연결, 유휴 종료, 트리 종료, 진행 알림에 따른 제한 연장 | 통과 |
| 호출 중 종료 | 통과. 세 방식 모두 2초 안에 끝남 |
| QA-02 가짜 서버(JS SDK) | 재현 안 됨. 설정에 적은 값만 전달 |
| 2.0.22의 `duo-mcp`와 비교(가짜 Ollama): 결과 8가지, 진행 알림, 도구 목록, 사용량 기록, 중첩 실행 거부 | 통과 |
| `internal/proc`, `internal/provider` | 통과 |
| 기존 `code-nav-win32-x64.exe`와 비교: 105개 요청(그래프·프로토콜 86, `gopls`·TypeScript 서버 19) | 응답이 글자까지 같음 |
| TypeScript 언어 서버가 없을 때 | 기존과 같은 안내 오류. JS·TS의 `lsp`만 안 되고 Go 탐색은 동작 |
| `internal/codenav`(설치된 `gopls` 검사 포함), JS 전체 22개 파일 161건 | 통과(JS 전체는 임시 사본에서, 작업 트리에서는 관련 5개 파일) |
| Linux·macOS | `go vet`만 통과. 실행 안 함 |

검사 중 고친 결함:

- Windows 환경 변수 `LOGONSERVER`·`USERDOMAIN`·`WINDIR`를 서버에 넘기지 않음
- 특수 문자가 든 인수를 배치 파일에 넘기면 서버가 시작되지 않음
- 호출이 진행 중일 때 닫으면 끝나지 않음. 이제 호출을 취소하고 서버에 알린 뒤 닫음

## QA 1차 검사 뒤 수정

| 결함 | 수정 | 확인 |
| --- | --- | --- |
| M-01 SSE 서버가 알려 준 다른 출처로 인증 헤더를 보냄 | 설정한 주소와 출처가 다르면 요청을 보내지 않고 2.0.22와 같은 오류를 냄 | `TestHeadersStayWithTheirServer` |
| M-02 숫자·참거짓 설정이 빈 문자열이 됨 | `args`·`env`·`headers`를 JS의 `String()`처럼 변환 | `TestServersMatch`(2.0.22와 비교) |
| M-03 확장자를 생략한 배치 파일에서 인수가 명령으로 실행됨 | 실제 파일을 먼저 찾은 뒤 배치 파일인지 판단. 상대 경로와 끝의 점·공백도 처리 | `TestBatchArgumentsAreNotCommands`, `TestServersMatch` |
| M-04 연결이 끝나는 순간 닫으면 연결이 남음 | 닫힌 뒤에는 등록하지 않고, `Close`가 시작 중이던 연결까지 닫고 끝남. 닫은 뒤의 `Ensure`는 오류 | `TestClosingWhileConnecting` |
| 실행 권한(macOS·Linux) | 코드 탐색을 시작하기 전에도 코어의 실행 권한을 고침 | `code-nav.test.js`(Windows에서 흉내 냄, 실제 OS 미실행) |
| 추가로 찾은 것: 설정의 `1.50`·`1e21` 표기 때문에 저장된 도구 목록을 2.0.22와 주고받지 못함 | 식별 값을 JS 표기로 계산 | `TestServersMatch` |

QA 재현 `TestQA*` 8개가 모두 통과합니다. 닫는 순간의 연결은 HTTP 995회, stdio 63회 중 0회 남았습니다. MCP의 종료·취소·재연결 검사는 `-race`로도 통과했습니다.

JS 전체 162건 중 `roadmap`의 "1.4 detached worker…"가 Go 검사와 함께 돌릴 때 1회 실패했고 단독 3회는 통과했습니다. 부하를 주고 16회씩 반복하면 현재 코드 3회, `709649c` 2회 실패하므로 이번 변경 전부터 있던 문제입니다. `src/queue.js`가 상태 파일을 바꾸는 순간 다른 쪽이 읽으면 실패하는 것으로 짐작합니다. QA가 `queue.js`의 이 결함은 따로 재현했지만, 이 검사의 실패가 같은 원인인지는 확인하지 않았습니다. 수정 여부는 QA가 사용자에게 여쭌 상태라 이번 변경에 넣지 않았습니다.

## 2.0.22와 다른 점

- 서버가 죽으면 다음 호출에서 다시 연결합니다. 실패한 호출을 자동으로 반복하지는 않습니다.
- 없는 명령은 `Connection closed` 대신 `spawn … ENOENT`로 알립니다.
- 명령을 현재 폴더에서 찾지 않습니다.
- 구조화된 결과의 숫자는 서버가 쓴 표기를 유지합니다(`1.50`).
- 코드 탐색을 어느 OS에서나 Go 설치 없이 쓸 수 있습니다. 전에는 Windows x64 외에는 Go가 필요했습니다.
- 내장 Duo 서버의 도구 목록에 기본값 `idempotentHint: false`가 함께 나옵니다.

## 남은 일

- [ ] 쓰지 않게 된 `src/code-nav/`와 `bin/code-nav-win32-x64.exe` 삭제(사용자 확인 후)
- [x] MCP 클라이언트의 제품 연결(QA 전)
- [x] `duo-mcp` 하위 명령과 제품 연결(QA 전)
- [ ] `/duo` 명령을 Go로 연결
- [ ] 실제 세 CLI로 `/duo plan` 실행(계정 사용량, 사용자 승인 필요)
- [ ] macOS·Linux 실행
