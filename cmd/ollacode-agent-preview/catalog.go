package main

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	ui "github.com/qqqqdh/ollacode/internal/ui/text"
)

type command struct {
	name, desc string
	needsArg   bool
	run        func(*chat, string, string) (tea.Cmd, error)
}

// Keep source order for stable ranking. A nil handler is documentation only.
var builtins []command

func init() {
	builtins = []command{
		{"pending", "대화 예약 관리 · /pending [resume|pause|clear|first 번호|remove 번호|edit 번호 요청]", false, pendingCommand},
		{"recover", "중단된 요청과 예약을 보류 상태로 복구", false, localCommand},
		{"profile", "프로젝트별 협업 모델·예산·역할 · save | load | show", false, nativeCommand},
		{"role", "모델별 역할 · /role claude 설명", false, nativeCommand},
		{"window", "모델별 압축 기준 · /window 토큰수", false, modelCommand},
		{"rewind", "마지막 직접 편집과 대화 함께 복원", false, nativeCommand},
		{"archive", "보관한 대화 보기 · 현재 프로젝트 전용", false, localCommand},
		{"start", "시작 안내 · 작업 선택", false, showCommand},
		{"newskill", "사용자 스킬 만들기 · /newskill 이름", false, nativeCommand},
		{"home", "현재 상태와 다음 작업 · F1", false, showCommand},
		{"logs", "도구 기록 펼치기 · Ctrl+O", false, showCommand},
		{"find", "대화 검색 · Ctrl+F", false, showCommand},
		{"progress", "최근 작업 단계", false, showCommand},
		{"bind", "단축키 설정 · /bind F2 search", false, showCommand},
		{"accounts", "외부 CLI 로그인 상태", false, nativeCommand},
		{"mode", "일반 · 설계 · 편집 · 협업", false, nativeCommand},
		{"collab", "Duo · Trio · Team 비교", false, nativeCommand},
		{"help", "분류별 명령 · /help 명령어", false, showCommand},
		{"economy", "지난 도구 결과 줄이기 [on|off]", false, modelCommand},
		{"budget", "요청별 토큰 예산 조회·변경 [숫자|off]", false, usageCommand},
		{"auto", "요청에 맞는 모델을 골라 독립 작업 실행", true, nativeCommand},
		{"service", "start · submit A | B | C · status · show ID · send ID 지시 · cancel ID · retry ID · stop", false, nativeCommand},
		{"team", "병렬 구현 · auto 목표 · start A | B | C · retry ID 모델 · apply ID [--pick]", false, nativeCommand},
		{"git", "상태 · log · stage 파일 · unstage 파일", false, nativeCommand},
		{"bg", "Trio 읽기 전용 검토를 백그라운드에서 시작", true, nativeCommand},
		{"live", "모델 요청 · 별도 연속 대화, stop 종료", false, nativeCommand},
		{"sandbox", "모델 파일 요청 · 파일 하나를 외부 모델에 전달해 제한 검토", false, nativeCommand},
		{"queue", "종료 후에도 유지 · add 요청 | list | show ID | cancel ID | resume ID", false, nativeCommand},
		{"dashboard", "실시간 작업 보드 · 작업 전환 및 결과 보기", false, nativeCommand},
		{"jobs", "백그라운드 작업 상태 또는 결과 [번호]", false, nativeCommand},
		{"cancel", "백그라운드 검토 중단 · /cancel 번호", true, nativeCommand},
		{"checkpoint", "Git 작업 파일 백업 · save | list | restore ID", false, nativeCommand},
		{"doctor", "CLI 설치와 버전 진단", false, nativeCommand},
		{"plan", "파일을 수정하지 않고 설계 · /plan 요청", true, nativeCommand},
		{"review", "Git 변경 검토 · /review [--staged] [파일]", false, nativeCommand},
		{"retry", "중단되거나 실패한 요청 다시 시도", false, retryCommand},
		{"fork", "현재 대화를 별도 세션으로 복제 [이름]", false, localCommand},
		{"clear", "대화 초기화 (새 세션)", false, clearCommand},
		{"compact", "대화를 요약해 컨텍스트 확보 [집중할 내용]", false, modelCommand},
		{"resume", "이전 대화 이어하기", false, localCommand},
		{"export", "대화를 마크다운 파일로 저장 [파일명]", false, nativeCommand},
		{"copy", "마지막 응답을 클립보드에 복사", false, nativeCommand},
		{"undo", "마지막 파일 변경 되돌리기", false, localCommand},
		{"status", "모델·컨텍스트·토큰·MCP 상태", false, showCommand},
		{"image", "이미지 첨부 [경로] (없으면 클립보드)", false, imagesCommand},
		{"attachments", "대기 중인 이미지 확인·개별 제거", false, imagesCommand},
		{"provider", "새 대화를 시작할 AI 선택", false, nativeCommand},
		{"edit", "터미널 코드 편집 · /edit 파일경로", true, nativeCommand},
		{"changes", "파일별 비교 · /changes history 또는 번호", false, showCommand},
		{"transcript", "현재 대화 다시 읽기", false, showCommand},
		{"diff", "Git 변경 비교 · /diff [--staged] [파일]", false, diffCommand},
		{"usage", "작업별 모델 사용량 · /usage [개수|all|cost|audit]", false, usageCommand},
		{"trio", "세 AI 동시 검토 · /trio plan|sprint 요청", true, nativeCommand},
		{"duo", "두 AI에게 설계 또는 공동 구현 요청 (/duo plan|sprint 요청)", true, nativeCommand},
		{"setup", "세 CLI 설치 및 옵션 호환성 확인", false, nativeCommand},
		{"effort", "현재 모델 추론 수준 · /effort [low|medium|high|…]", false, nativeCommand},
		{"model", "Ollama 로컬 모델 · Codex · Claude Code · Antigravity 선택", false, modelCommand},
		{"models", "설치된 Ollama 모델", false, modelCommand},
		{"mcp", "MCP 서버 관리 (add·import·enable…)", false, nativeCommand},
		{"tools", "사용 가능한 도구 [검색어]", false, showCommand},
		{"pin", "MCP 도구를 모델에 직접 노출", true, nativeCommand},
		{"unpin", "MCP 도구 직접 노출 해제", true, nativeCommand},
		{"skills", "스킬 목록/검색 [검색어|reload]", false, nativeCommand},
		{"ponytail", "🐴 Ponytail 모드 [lite|full|ultra|off|default]", false, nativeCommand},
		{"permissions", "권한 모드 설정", false, nativeCommand},
		{"fast", "⚡ 빠른 모드 (저사양용: 짧은 프롬프트·핵심 도구만) [on|off|default on|off]", false, nativeCommand},
		{"yolo", "모든 도구 자동 실행 토글", false, nativeCommand},
		{"think", "Ollama thinking 모드 [on|off]", false, modelCommand},
		{"memory", "메모리 파일 보기/열기", false, nativeCommand},
		{"keys", "단축키 목록", false, showCommand},
		{"config", "설정 파일 위치", false, showCommand},
		{"exit", "종료", false, exitCommand},
	}

}

// Go-only built-in skill commands. Outside builtins so the JS catalog parity holds.
// Filled in init: /macro dispatches commands, which would make a cycle here.
var previewCommands []*command

func init() {
	previewCommands = []*command{&windevCommand, &privateCommand, &crosscheckCommand, &liteCommand, &routeCommand, &macroCommand, &hwpCommand, &duelCommand}
}

// /sessions is a preview-only shortcut. It must not change the JS index.
var sessions = command{"sessions", "현재 폴더의 저장된 대화 목록 · --save", false, localCommand}
var groups = []struct{ label, names string }{
	{"대화", "start home resume archive transcript rewind fork clear compact export copy image attachments memory retry pending recover exit"},
	{"편집", "plan edit changes undo diff git review checkpoint"},
	{"모델", "model models mode effort provider auto live window fast think ponytail economy budget"},
	{"협업", "team duo trio dashboard collab jobs bg cancel queue profile role service sandbox"},
	{"설정·진단", "status accounts find logs progress bind doctor setup usage permissions config mcp skills tools keys help newskill pin unpin yolo"},
}
var shortcuts = []struct{ name, desc string }{
	{"model", "모델과 추론 수준 선택"}, {"resume", "이전 대화 이어가기"},
	{"plan", "파일을 바꾸지 않고 설계"}, {"edit", "파일 열기"},
	{"changes", "최근 편집 비교"}, {"team", "병렬 작업 시작·복구"},
	{"status", "현재 환경과 사용량"}, {"help", "분류별 명령 안내"},
}

func lookup(name string) *command {
	if name == desktopCommand.name {
		return &desktopCommand
	}
	for _, c := range previewCommands {
		if name == c.name {
			return c
		}
	}
	if name == sessions.name {
		return &sessions
	}
	for i := range builtins {
		if builtins[i].name == name {
			return &builtins[i]
		}
	}
	return nil
}

func matches(q string) []command {
	var out []command
	if q == "" {
		for _, shortcut := range shortcuts {
			c := *lookup(shortcut.name)
			c.desc = shortcut.desc
			out = append(out, c)
		}
		return out
	}
	q = strings.ToLower(q)
	if len(q) >= 4 && strings.HasPrefix(desktopCommand.name, q) {
		out = append(out, desktopCommand)
	}
	for _, c := range previewCommands {
		if len(q) >= 3 && strings.HasPrefix(c.name, q) {
			out = append(out, *c)
		}
	}
	for _, c := range builtins {
		if strings.HasPrefix(c.name, q) {
			out = append(out, c)
		}
	}
	if len(out) > 0 {
		slices.SortStableFunc(out, func(a, b command) int { return len(a.name) - len(b.name) })
		return out
	}
	var subseq, desc []command
	for _, c := range builtins {
		if strings.Contains(c.name, q) {
			out = append(out, c)
			continue
		}
		rest := q
		for _, ch := range c.name {
			if len(rest) > 0 && rune(rest[0]) == ch {
				rest = rest[1:]
			}
		}
		if rest == "" {
			subseq = append(subseq, c)
		} else if jscompat.Len(q) > 1 && strings.Contains(strings.ToLower(c.desc), q) {
			desc = append(desc, c)
		}
	}
	out = append(append(out, subseq...), desc...)
	return out[:min(len(out), 60)]
}

func guide(width int, topic string, markUnsupported bool) []string {
	if topic != "" {
		name := strings.TrimPrefix(topic, "/")
		c := lookup(name)
		if c == nil {
			return []string{"명령을 찾을 수 없습니다. /help 에서 목록을 확인하세요."}
		}
		body := "/" + name + "\n" + strings.ReplaceAll(c.desc, " · ", "\n")
		if name == "team" {
			body = "/team\n병렬 구현\n\n/team auto 목표\n/team start A | B | C\n/team list\n/team retry ID 모델\n/team apply ID --pick"
		}
		return ui.WrapWords(body, width)
	}
	col := 0
	for _, c := range builtins {
		col = max(col, min(16, len(c.name)+3))
	}
	out := []string{ui.Fit("세부 사용법  /help team    단축키  /keys", width)}
	for _, group := range groups {
		out = append(out, "", ui.Fit("[ "+group.label+" ]", width))
		for _, name := range strings.Fields(group.names) {
			c := lookup(name)
			desc, _, _ := strings.Cut(c.desc, " · ")
			prefix := ""
			if markUnsupported && c.run == nil {
				prefix = "· "
			}
			out = append(out, ui.Fit(prefix+ui.PadEnd("/"+name, col)+desc, width))
		}
	}
	return out
}
