# JS ↔ Go 계약 · 규약 1

`ollacode-core`와 stdio로 JSON-RPC 2.0을 주고받습니다. 한 줄에 UTF-8 JSON 메시지 하나, 최대 32 MiB이며 로그는 stderr로만 나갑니다.

| 방향 | 호출 | 내용 |
| --- | --- | --- |
| JS → Go | `initialize` | 규약 번호와 패키지 버전이 모두 같아야 합니다. 다르면 `-32001`로 끝납니다. |
| JS → Go | `tool.plan` | `decision`은 `allow`·`ask`·`deny`. `deny`에는 planId가 없고 `stage`가 `policy`(권한 규칙) 또는 `target`(대상 파일·패턴)입니다. 편집이면 `edit`에 경로, 바꾸기 전후 내용, 바꾼 횟수가 옵니다. |
| JS → Go | `tool.run` | 계획을 꺼내 한 번만 실행합니다. 세션이 다르거나 만료된 계획은 `-32003`입니다. 실행 직전에 정책, 경로, 편집 대상의 내용을 다시 확인합니다. |
| Go → JS | `ui.confirm` | `ask` 계획의 실행 중에 묻습니다. 응답의 planId가 다르거나 오류면 거절로 봅니다. `always: true`면 코어가 이 세션에서 `key`(폴더·제공자·도구·인자)를 기억합니다. |
| Go → JS | `event` | runId별 `seq`가 1부터 늘어납니다. `tool:end`는 작업마다 한 번입니다. |
| JS → Go | `cancel` | 해당 runId의 남은 계획과 실행을 취소합니다. 반복해도 안전합니다. 코어가 파일을 이미 쓴 편집은 취소되지 않고 성공으로 답합니다. |
| JS → Go | `session.reset` | 세션의 계획과 기억한 승인을 지우고, 승인을 기다리는 실행을 취소합니다. 새 대화와 세션 전환에서 부릅니다. |

오류 코드: `-32000` 도구 오류, `-32001` 버전, `-32002` 초기화 전, `-32003` 계획, `-32004` 취소, `-32005` 거절.
도구 오류의 `data.code`에는 `ENOENT` 같은 Node 형식 코드가 들어갑니다.

`tool.plan`의 `mode`는 `ask`(기본)·`acceptEdits`·`auto`, `provider`는 정책을 찾는 이름(기본 `ollama`)입니다.
도구는 `read_file`·`list_dir`·`glob`·`grep`·`write_file`·`edit_file`·`run_shell`과 `external`입니다.
`external`은 아직 JS가 실행하는 도구(MCP, 스킬, 이미지)의 권한 판정용입니다. 인자는 `name`·`label`·`mcp`·`readOnly`·`edits`·`preview`·`arguments`이고, `tool.run`이 성공했을 때만 JS가 한 번 실행합니다.
`run_shell` 결과에는 `isError`가 있습니다. 취소된 명령은 `-32004`의 `data.text`에 그때까지의 출력을 담습니다.
쓰지 않은 계획은 5분, 열린 승인 질문은 12시간 뒤 만료됩니다.

연결이 끊기면 코어는 실행과 승인을 모두 취소하고 끝납니다. JS는 실패를 알리고 재시도하거나 JS 구현으로 대신하지 않습니다.
`approval_probe`는 `--test-tools`로 시작했을 때만 있으며 파일을 건드리지 않습니다.

- `messages.schema.json`: 메시지 형식. `test/core.test.js`가 예제 전체와 실제 응답을 검사합니다.
- `examples.json`: 정상·오류 대화. Go 테스트와 JS 테스트가 같은 내용을 재생합니다. `$plan`은 직전에 받은 planId입니다.
