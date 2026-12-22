# 2단계 데이터 계층 결과

- 날짜: 2026-12-22 · 환경: Windows 11 x64, Go 1.26.0
- 범위: 설정·신뢰·프로필·사용량, 암호화 세션·입력 기록·복구, 체크포인트, 스킬
- 상태: **Go 패키지와 검사만 있음. 제품 경로는 아직 JS를 씁니다.** `session.load`·`session.save`는 코어에 연결하지 않음

새 폴더에만 파일을 추가했습니다. JS 소스, `go.mod`, `internal/core`·`tools`·`permission`·`ui`·`preview`는 바꾸지 않았습니다. 외부 의존성도 없습니다.

## 패키지

| 패키지 | 옮긴 JS | 시작점 |
| --- | --- | --- |
| `internal/config` | config, trust, profiles, usage, economy의 `costs`, guard의 `policy` | `UserHome()`, `Home.Load`, `Home.Policy`, `Home.Track` |
| `internal/session` | vault, sessions, privacy, pending의 `Recovery`, repl의 입력 기록, checkpoints, guard의 `mask` | `NewVault`, `NewStore`, `OpenHistory`, `NewRecovery`, `Checkpoint` |
| `internal/skills` | skills | `New(Options)` |
| `internal/atomicfile` | 임시 파일 저장 후 교체 | `Write`, `SetAside` |
| `internal/jscompat` | 키 순서를 지키는 JSON, `realpathSync`, UTF-16 길이, `\s` | `Parse`, `Realpath` |

`Vault`는 프로세스에 하나만 만들어 함께 쓰면 됩니다. 키를 한 번만 풉니다.

## 검사 결과 (Windows)

| 검사 | 결과 |
| --- | --- |
| JS와 양방향 비교 `go test ./internal/compat` | 13개 통과, 건너뜀 0. HOME 경로에 한글과 공백 포함 |
| 마스킹 비교 | 무작위 문장 20,003개, 그중 1,930개가 마스킹 대상. 차이 0 |
| 손상·키 분실·동시 저장·저장 중 강제 종료 `go test ./internal/session` | 통과 |
| 여섯 프로세스가 동시에 첫 키 생성 | 60회 반복 통과. 처음에는 25회 중 3회 실패했고, Windows의 일시적 폴더 잠금에 재시도를 넣어 해결 |
| QA-07 조건 (35개 저장, 보관, 비밀값, 접근 권한) | Go 저장 경로에서 통과. `qa-repro`는 아직 JS 경로만 검사 |
| 전체 `go vet ./...` | 통과 |

비교 검사는 `src/`의 실제 모듈을 Node로 실행합니다. Node가 없으면 건너뜁니다. 입력 기록 함수는 `repl.js`에서 원문을 잘라 쓰므로, `loadHistory`나 `rememberHistory`의 이름을 바꾸면 이 검사가 실패합니다.

## 2.0.22와 다르게 한 것

| 상황 | 2.0.22 | Go |
| --- | --- | --- |
| 손상됐거나 키가 맞지 않는 세션·입력 기록에 저장 | 덮어씀 | `*.corrupt-<시각>-<ID>`로 옮긴 뒤 저장 |
| 해석할 수 없는 `config.json`에 설정 저장 | 새 값만 남기고 덮어씀 | 오류. 원본 유지 |
| 복구 기록 하나가 손상됨 | 전체 목록 실패 | 나머지를 보여주고 오류를 함께 반환 |
| 설정·신뢰·프로필 저장 | 바로 쓰기 | 임시 파일 후 교체. 새 설정 파일은 0600 |
| `/usage` 날짜 | 시스템 언어 | 한국어 형식 고정 |
| 제목·미리보기가 이모지 중간에서 잘릴 때 | 반쪽 문자가 남음 | 그 이모지를 뺌 |

앞의 세 가지는 계획의 "원본을 덮어쓰지 않습니다"에 맞춘 것입니다.

## 남은 일

- 코어에 `session.load`·`session.save`를 연결하고 JS가 호출하게 하기. `internal/core/server.go`를 고쳐야 해서 0.6·1단계 작업과 조율이 필요함
- `permission`이 `Home.Policy`와 `Home.Trusted`를 쓰도록 연결
- `icacls`와 `git`을 직접 실행함. 1단계의 `proc`가 생기면 옮기기
- 내장 MCP 서버(`duo`, `code-nav`)의 실행 명령은 채우지 않음. 3.2단계에서 결정
- 공급자별 토큰 집계 변환(`meter`의 필드 이름 처리)은 3.1단계에서 옮기기
- macOS·Linux: 컴파일 검사(`go vet`)만 통과. 실행하지 않음
- 실제 사용자 기록으로는 시험하지 않음. 모두 임시 HOME에서 실행함
