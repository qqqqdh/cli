# 3.2단계 중 먼저 옮긴 부분: Duo

- 날짜: 2026-12-22 · 환경: Windows 11 x64, Go 1.26.0
- 범위: 두 모델의 설계, 분담 구현, 교차 검토
- 상태: **Go 패키지와 검사만 있음. 3.2단계 완료가 아니며 제품 경로는 아직 JS를 씁니다.**

MCP 클라이언트, 내장 Duo MCP 서버, `code-nav` 분리는 하지 않았습니다. `src`와 `go.mod`는 바꾸지 않았습니다.

## 패키지

| 파일 | 옮긴 JS | 내용 |
| --- | --- | --- |
| `internal/duo/duo.go` | `duo.js`의 `runDuo` | 단계 진행, 완료 판정, 담당 범위 검사 |
| `internal/duo/local.go` | `duoLocal.js` | 로컬 모델의 파일 조회와 편집 |
| `internal/duo/roles.go` | `duoRoles.js` | 역할 이름, `/duo` 인수, 담당 파일 목록 |
| `internal/duo/snapshot.go`, `stamp_*.go` | `duoWorkspace.js` | 작업 폴더의 변경 파일 확인 |
| `internal/ollama/client.go` | `duoLocal.js`의 요청 | `Request`에 `Format`(답변 형식)과 `Whole`(한 번에 받기) 추가 |
| `internal/provider/live.go` | 해당 없음 | 공백 문자 목록을 `jscompat.Space`로 통일(동작 같음) |

## 연결 방법

```go
name, input, err := duo.ParseCommand(arg) // /duo 뒤의 글
report, err := duo.Run(ctx, name, input, duo.Options{
	Dir: cwd, Config: cfg, Run: duo.Participants(client, cfg), Progress: show,
})
```

- `client`는 `Start`를 채운 `provider.Client`입니다. 로컬 모델만 쓰면 `Start`가 없어도 됩니다.
- `config.Home.Track` 안에서 호출하면 사용량과 예산이 적용됩니다.
- `ctx`를 취소하면 취소 원인을 그대로 돌려줍니다. 단계 실패 오류에는 완료된 단계와 부분 변경 안내가 들어갑니다.
- 역할 형식은 `duo.RolePattern`, 단계 제한 시간은 `duo.StageTimeout(cfg)`로 읽습니다.
- MCP 서버를 만들 때는 도구 인수를 그대로 `Run`의 `input`에 넘기면 됩니다. 모르는 인수는 `Run`이 거절합니다.

## 검사 결과 (Windows)

같은 입력을 2.0.22의 JS 모듈과 Go에 넣어 비교했습니다. 아래에 적은 문구 차이 말고는 0입니다.

| 검사 | 규모 |
| --- | --- |
| 전체 진행. 각 참여자가 받은 지시문, 권한, 담당 파일과 최종 보고 | 작업 600개 |
| 로컬 모델 단계. 가짜 Ollama가 받은 요청, 보고, 오류, 편집 뒤의 파일 | 단계 400개 |
| 역할, `/duo` 인수, 담당 파일 목록 | 각 1,500개 |
| 변경 파일 확인 | 60회 |

- 코드를 일부러 고장 낸 8가지를 모두 검사가 잡았습니다. 처음에는 2가지를 놓쳐 읽기 한도와 작업 폴더 안쪽 링크 검사를 추가했습니다.
- 취소, 시간 초과, 링크를 통한 작업 폴더 이탈, 수정 시각을 되돌린 파일은 Go 테스트로만 확인했습니다.

### QA에서 찾아 고친 결함

[QA 보고서](../../../QA/results/go-stage3.2-duo/README.md)의 2건입니다. 수정 전에 실패하고 수정 후에 통과하는 검사를 넣었습니다. 2026-12-22 QA 재검사를 통과했습니다(Windows).

| 번호 | 문제 | 수정 |
| --- | --- | --- |
| D-01 | Windows에서 다른 프로그램이 바뀌지 않은 파일을 잠그면 스프린트가 멈춤 | 파일을 열지 않고 속성만 먼저 비교. 바뀐 파일만 내용을 읽음 |
| D-02 | 여러 줄로 된 JSON 응답을 거절함 | `Whole` 요청은 본문 전체를 한 번에 해석 |

## 2.0.22와 다른 점

| 상황 | 2.0.22 | Go |
| --- | --- | --- |
| 폴더가 검사 직후 링크로 바뀜 | 작업 폴더 밖에 쓸 수 있음 | `os.Root`가 막음 |
| 새 파일을 쓰다가 실패하거나 취소됨 | 일부만 쓴 파일이 남을 수 있음 | 지움 |
| 단계 시간 초과, JSON이 아닌 답, UTF-8이 아닌 파일, 폴더를 만들 수 없음 | Node의 영어 오류 | 한국어 안내 |
| 편집 단계 뒤에 변경 파일을 확인하지 못함 | 원래 오류만 표시 | 완료된 단계와 부분 변경 안내를 함께 표시 |
| Ollama HTTP 오류의 JSON 본문 | 원문 그대로 | `error` 값만 |
| Ollama가 200으로 답했지만 `error`만 있음 | 단계 응답이 끝나지 않았다는 안내 | `HTTP 500: <오류>` |
| Ollama의 빈 본문 | Node의 영어 오류 | 응답이 완료 전에 끝났다는 안내 |
| 모델의 답이 배열임 | 단계를 완료하지 못했다는 안내 | 정해진 형식(JSON)이 아니라는 안내 |
| 읽기 전용 파일 교체 | `EPERM`과 절대 경로 | `Access is denied`와 상대 경로 |
| 모델에게 보여 주는 폴더 목록의 순서 | 파일 시스템 순서 | 이름순 |

## 남은 일

- 내장 Duo MCP 서버와 `/duo` 명령 연결
- **실제 세 CLI로 `/duo plan` 실행.** 3.2단계 완료 기준이며 계정 사용량을 쓰므로 하지 않음
- 실제 Ollama 모델과의 협업도 하지 않음. 가짜 서버로만 확인함
- macOS·Linux: 컴파일 검사만 통과. 실행하지 않음
- `/duo`는 2.0.22처럼 저장한 추론 수준을 외부 CLI에 넘기지 않음. 바꿀지는 3.1단계의 모델 설정과 함께 결정
