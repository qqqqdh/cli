# 4단계 중 먼저 옮긴 부분

- 날짜: 2026-12-22 · 환경: Windows 11 x64, Go 1.26.0
- 범위: 문맥 요약과 압축, 도구 호출 검사, 예약 상태, Ollama 통신
- 상태: **Go 패키지와 검사만 있음. 4단계 완료가 아니며 제품 경로는 아직 JS를 씁니다.**

권한·도구 실행·프로세스(1단계)가 없어도 되는 부분만 골랐습니다. `src`, `go.mod`, `internal/core`·`tools`·`permission`·`ui`·`preview`는 바꾸지 않았습니다.

## 패키지

| 패키지 | 옮긴 JS | 시작점 |
| --- | --- | --- |
| `internal/convo` | context, economy의 `compactTools`, routing의 `uniqueResults`, agent의 `summarize`·`prepareContext`·`compact` | `Conversation.Prepare`, `Conversation.Compact` |
| `internal/convo` | toolCalls | `ParseToolCall`, `ToolInputError` |
| `internal/convo` | pending의 `Pending` | `Pending.Take`, `Stop`, `Command`, `Restore` |
| `internal/ollama` | ollama | `New(host).Chat`, `Complete`, `Models`, `Capabilities` |
| `internal/jscompat` | (추가) JS와 같은 JSON 표기 | `Value.Normalize` |

- `Conversation.Summarize`에 모델 호출 함수를 넣습니다. Ollama는 `Client.Complete`로 연결하며, 예는 `convo_test.go`의 `TestPrepareMatchesAgent`에 있습니다.
- `Chat`은 `ctx`를 취소하거나 반복을 중간에 멈추면 연결을 닫아 서버의 생성도 멈춥니다.
- 도구·thinking 미지원 재시도는 `LacksTools(err)`, `LacksThinking(err)`로 판단합니다.
- 사용량은 `config.Home.Track` 안에서 호출하면 자동으로 기록됩니다.

## 검사 결과 (Windows)

모두 같은 입력을 2.0.22의 JS 모듈과 Go에 넣어 비교했고 차이가 0입니다.

| 검사 | 규모 |
| --- | --- |
| 실제 JS `Agent`와 Go가 같은 가짜 Ollama 서버 사용. 보낼 메시지, 저장 기록, 체크포인트, 요약 요청 본문 비교 | 무작위 대화 80개, 요약 요청 133회. 서버 오류, 빈 답, 끊긴 답 포함 |
| 크기 추정, 압축 경계, 중복·긴 결과 축약 | 무작위 대화 250개, 그중 압축 대상 173개 |
| 발췌와 진단 줄 보존 | 각 1,500개 |
| 잘못된 도구 호출 | 3,006개 |
| 예약 조작 순서 | 800개, 각 12단계 |
| Ollama 스트림 | 응답 11종. 글자 중간에서 나뉜 조각, 중간 오류, 미완료, 400·404·500·503 포함 |

취소, 연결 끊김, 서버 없음, 예산 초과는 Go 테스트로만 확인했습니다.

## 2.0.22와 다른 점

| 상황 | 2.0.22 | Go |
| --- | --- | --- |
| 이모지 중간에서 잘린 글 | `\ud83d` 같은 반쪽 문자를 보냄 | U+FFFD를 보냄. JSON을 읽는 Go 서버에서는 같은 글자 |
| 응답 도중 연결이 끊김 | Node의 `terminated` 오류 | "네트워크 응답이 완료 전에 끝났습니다" 안내 |
| 응답 한 줄의 크기 | 제한 없음 | 64 MiB |

## 남은 일

- 에이전트 루프: 도구 실행, 멈춤 감지, 재연결. 1단계의 도구와 권한이 필요함
- 예열(`warm`), 이미지 첨부, `webContext`
- 실제 Ollama 모델과의 대화는 하지 않음. 가짜 서버로만 확인함
- macOS·Linux: 컴파일 검사만 통과. 실행하지 않음
- `internal/preview`에도 화면 시험용 예약 처리가 있음. 제품에 연결할 때 하나로 합치기
