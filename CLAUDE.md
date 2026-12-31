# PBai_backEnd

PBai의 Go API 서버다. 프론트는 별도 저장소 [PBai_front](https://github.com/1ncarnati0n/PBai_front)이고, 같은 부모 폴더에 나란히 클론한다.

- 시작 전에 [docs/history.md](docs/history.md)를 읽는다. 지금 상태, 결정한 것과 그 이유, 함정, 다음 할 일이 있다.
- 설계는 [ARCHITECTURE.md](ARCHITECTURE.md)를 본다. Rust 규칙은 옮기지 않기로 했다(2026-12-20, history.md §6 맨 위). [docs/port-inventory.md](docs/port-inventory.md)는 참고용이고, 줄 번호는 태그 `legacy-rust` 기준이다.
- 응답과 문서는 한국어로 쓴다.
- 실주문은 구현하지 않는다. 키와 토큰은 서버 환경 변수에만 둔다. `.env`, `data/`, DB 파일은 커밋하지 않는다.
- 기존 데이터는 지우거나 덮어쓰지 않는다. 커밋과 push는 아래 브랜치 규칙을 따른다. `main`에는 요청받았을 때만 올린다.
- API를 바꾸면 `make generate`를 돌리고 `contracts/openapi.json`을 함께 커밋한다. 프론트에서는 `pnpm sync:api`를 돌린다.
- 끝났다고 말하기 전에 `make verify`를 돌린다.

## 브랜치 (2026-12-31 결정)

작업 브랜치 → `stage` → `main`. 실계좌(LIVE)와 유료 AI는 `main`에서만 쓰고, `stage`와 작업 브랜치는 모의 자료(MOCK)와 지어낸 AI 답으로만 돈다. 혼자 개발하므로 PR은 만들지 않는다. 두 저장소가 같다. `make dev`는 `main`이 아니면 `.env`가 `live`여도 MOCK으로 띄운다.

- **작업 브랜치:** `stage`에서 따서 고치고 커밋한다(이름은 자유). `make verify`를 통과하면 `git merge --ff-only`로 `stage`에 합쳐 push하고 브랜치를 지운다. 사용자가 `stage`를 띄워 보고 있으면 그 폴더의 브랜치를 바꾸지 말고 `git worktree`로 따로 연다.
- **`stage`:** 사용자가 모의 자료로 보며 검토하는 버전이다. 여기서 바로 고치지 않는다.
- **`main`:** 실계좌와 실제 AI로 믿고 쓰는 버전이다. 사용자가 올리자고 할 때만 `git merge --ff-only stage`로 올린다. 여기서 바로 고치지 않는다.
- **급한 버그:** 같은 길로 고친다.
- **실계좌 DB:** `main`만 `data/live/pbai.db`를 쓴다. DB 구조를 바꾼 `main`을 한 번 켜면 옛 코드는 그 DB를 열지 못하므로, 그런 변경은 `main`에 올리기 전에 사용자에게 알린다.
- **API가 바뀔 때:** PBai_front와 짝으로 올린다. 필드를 더할 때는 백엔드를 먼저, 지우거나 이름을 바꿀 때는 프론트를 먼저 올린다. `main`에도 같은 때에 올린다.
