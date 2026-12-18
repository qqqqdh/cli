# 식당 검색과 상세 페이지 실험

이 브랜치에서 CLI와 독립적으로 실행합니다. 기존 SKUEAT의 [식당 230곳](https://github.com/skucoc26-eng/skueat/blob/37442e0404fbd5d0d13bdd6a235040ff8b3322ad/cmd/restaurants.json)을 활용한 두 가지 로컬 시제품입니다. 운영 서비스와 분리해 2026년 12월 18일 Codex를 활용해 구현하고 확인했습니다.

## 검색 결과를 보고 돌아와도 조건을 유지하기

[React 화면](app.tsx)에서 검색어와 분류는 현재 방문 기록을 바꾸고, 상세 화면을 열 때만 기록을 추가합니다. 뒤로 가면 URL 해시를 읽어 목록을 복원하고 선택한 카드로 키보드 초점을 돌립니다.

[Edge 자동화 테스트](test.cjs)로 360, 390, 768, 1366px에서 다음 과정을 확인했습니다. [실행 결과](test.json)는 브라우저 동작을 기록한 자료이며 실제 사용자의 행동 변화는 측정하지 않았습니다.

1. 명학 검색 후 치킨 선택 → 5곳 표시 → 새로고침 후 같은 조건 유지
2. 카드에서 Enter → 상세 열기 → 뒤로 가기 → 카드에 초점 복귀
3. Esc로 닫기 → 결과 없는 검색 → 전체 목록 230곳으로 복귀

## 스크립트를 끈 상태에서도 식당별 주소 열기

[정적 HTML 생성기](static/places.tsx)는 장소 ID를 파일명으로 사용합니다. [검증 코드](static/check.cjs)로 기존 템플릿의 카드 0개, 정적 목록의 상세 링크 230개와 개별 문서의 이름·제목·주소·지도 링크를 확인했습니다. [실행 기록](static/result.log)에는 고유 제목 수를 포함했습니다. 실제 검색 노출은 측정하지 않았습니다.

## 실행

이 브랜치 전체를 체크아웃하고 이 디렉터리에서 실행하세요. Node.js 24, npm과 Microsoft Edge 환경에서 검증했습니다. 첫 빌드에서는 [준비 스크립트](prepare.cjs)가 SKUEAT 공개 커밋의 데이터와 원본 템플릿을 내려받아 파일 버전을 확인합니다.

```sh
npm ci
npm run build
npm install --no-save playwright
npm test
npm run static
```

검색 화면은 생성된 index.html을, 정적 목록은 static/site/index.html을 브라우저에서 여세요. 카카오맵 이동에는 인터넷 연결이 필요합니다.
