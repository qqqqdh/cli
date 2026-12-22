# 하위 명령 목록 · 2.0.22 기준

이전할 때 하나씩 대조하는 목록입니다. 소스(`src/repl.js`, `src/index.js`와 각 모듈)의 분기에서 뽑았습니다. 전체 72개 이름은 0단계 `commands.md`에 있습니다.

## 대화형 명령

| 명령 | 하위 명령·값 | 처리 위치 |
| --- | --- | --- |
| `/pending` | `resume` `pause` `clear` `first N` `remove N` `edit N 요청` | pending.js |
| `/profile` | `save` `load` `show` | profiles.js |
| `/role` | `<모델> 설명` | profiles.js |
| `/bind` | `F2`~`F12` + `home` `history` `search` `logs` `progress` `off` | consoleFlow.js |
| `/mode` | `일반` `설계` `편집` `협업` | repl.js |
| `/economy` | `on` `off` | repl.js |
| `/budget` | `<숫자>` `off` | usage.js |
| `/service` | `start` `submit A \| B \| C` `status` `show ID` `send ID 지시` `cancel ID` `retry ID` `stop` `autostart on\|off\|status` | service.js, autostart.js |
| `/team` | `list` `start` `auto` `show` `apply ID [--pick]` `finish` `ask ID 모델 질문` `review` `verify` `isolated` `retry ID 모델` `reassign` | team.js |
| `/git` | `status` `log` `stage 파일` `unstage 파일` | desk.js |
| `/live` | `claude\|codex\|antigravity 요청` `stop` | live.js |
| `/queue` | `add 요청` `list` `show ID` `cancel ID` `resume ID` | queue.js |
| `/checkpoint` | `save` `list` `restore ID` | checkpoints.js |
| `/review`, `/diff` | `--staged` `[파일]` | repl.js |
| `/changes` | `history` `<번호>` | repl.js |
| `/usage` | `<개수>` `all` `cost` `audit` | usage.js |
| `/trio`, `/duo` | `plan 요청` `sprint 요청` | team.js, duo.js |
| `/provider` | `ollama` `codex` `claude` `antigravity` | repl.js |
| `/effort` | `low` `medium` `high` `xhigh` `max` `default` (모델별) | repl.js |
| `/mcp` | `list`/`ls` `presets` `add` `import <원본\|all>` `connect` `stop` `essential` `enable` `disable` `reconnect` `remove`/`rm` `get` `help` · `-s, --scope` | mcpCommands.js |
| `/skills` | `reload` `<검색어>` | skills.js |
| `/ponytail` | `off` `lite` `full` `ultra` `default` | repl.js |
| `/permissions` | `ask` `acceptEdits` `auto` · 항상 허용 비우기는 메뉴에만 있음 | permissions.js |
| `/fast` | `on` `off` `default on\|off` | repl.js |
| `/think` | `on` `off` | repl.js |
| 자유 인자만 | `/window` `/newskill` `/logs` `/find` `/help` `/auto` `/bg` `/sandbox` `/jobs` `/cancel` `/plan` `/fork` `/compact` `/export` `/image` `/edit` `/transcript` `/model` `/tools` `/pin` `/unpin` | repl.js |

나머지 명령은 인자가 없습니다.

## 실행 파일 명령

`setup` · `study` · `doctor [--compat]` · `trio 요청` · `checkpoint …` · `trust [allow|revoke]` · `update status|install|rollback|github|watch|check|off` · `usage …` · `diff …` · `isolate 파일` · `service …` · `sandbox 모델 파일 요청` · `queue …` · `mail 팀ID 모델|all 메시지` · `project-check` · `collab` · `duo-mcp [--root 폴더]` · `mcp …` · `skills [검색어]`

내부 전용: `service-login`, `service-worker`, `queue-worker`

옵션: `--provider` `-m/--model` `-p/--print` `-i/--image` `-f/--fast` `--ponytail` `--yolo` `--one-shot` `--restricted` `--no-mcp` `--max-turns` `--budget` `--ctx` `-c/--continue` `-r/--resume` `-v/--version` `-h/--help`

## 도움말과 실제 처리가 다른 곳

`/team list`·`review`·`reassign`·`finish`, `/usage audit`, `/mcp ls`·`rm`은 처리되지만 `ollacode --help`에 없습니다. 이전할 때 빠뜨리기 쉬운 항목입니다.
