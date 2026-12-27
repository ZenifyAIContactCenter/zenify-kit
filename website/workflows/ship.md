---
title: "ship: verify và mở PR"
---

# ship: verify và mở PR

`/znf:ship` là bước cuối của mọi workflow. Nó chạy lint, build, contract gate, verify hành vi (gồm **kiểm thử UI** khi diff chạm giao diện) và review độc lập, rồi commit, push và mở PR. Ship không merge.

## Khi nào dùng

Dùng `/znf:ship` khi code đã xong và sắp commit. Ba workflow `/znf:cook`, `/znf:fix`, `/znf:hotfix` gọi ship ở bước cuối. Khi đi đường không dùng workflow, bạn tự gọi.

PR chỉ được mở qua `/znf:ship`, kể cả khi subagent làm việc song song: mỗi PR một lượt ship.

Không dùng `/znf:ship` khi chưa verify được gì. Ship không thay thế bước tự chạy thử code.

## Cách gọi

```text
/znf:ship
```

Agent tự route vào ship khi code xong, bạn không cần gõ lệnh. Ba workflow còn lại gọi ship vô điều kiện ở bước cuối.

## Viết yêu cầu

Ship tự suy ra phạm vi từ file đã đổi. Bạn không cần liệt kê gì thêm.

| Trường | Nội dung |
|---|---|
| Intent | Đường dẫn plan nếu tới từ `/znf:cook`. Nguyên nhân đã xác nhận nếu tới từ `/znf:fix` hoặc `/znf:hotfix`. Mục tiêu bạn nêu ra nếu đi đường không dùng workflow |

## Các bước

```mermaid
flowchart TD
  A["1. Xác định phạm vi"] --> B["2. Lint, build"]
  B -->|Chạm resource chung| D["3. Contract gate"]
  B --> E["4. Verify hành vi<br/>(UI nếu chạm giao diện)"]
  D --> E
  E --> F["5. Review độc lập"]
  F -->|Còn CRITICAL/HIGH, vòng 1-2| H["Sửa cả wave, chạy lại check"]
  H --> F
  F -->|Còn mở sau vòng 2| I["Dừng, không commit"]
  F -->|Hết finding| J["6. Thứ tự deploy"]
  J --> K["7. Board, commit, push, mở PR"]
  class A,B,D,E,F,H,J,K action
  class I stop
```

*Các bước của một lần chạy ship*

| Bước | Kit làm gì | Bạn làm gì |
|---|---|---|
| 1 | Xác định vùng thay đổi từ file đã đổi | Không cần làm gì |
| 2 | Chạy các lệnh `checks` mà repo khai trong `.claude/worktree.json` và áp cho file đã đổi (`zenify wt checks`), lấy output thật. Repo không khai thì lint và build/typecheck vùng đó như cũ; có khai nhưng không check nào phủ thì ghi rõ trên board, không tính là pass. Xem [Check do repo khai](/concepts/base-ref-and-ports#wt-checks) | Đọc output |
| 3 | Nếu chạm DB collection, endpoint, queue hoặc channel chung, chạy contract gate | Đọc repo nào bị ảnh hưởng |
| 4 | Verify hành vi: test bị ảnh hưởng so với base (hotfix: full suite), hoặc `/znf:run`. **Nếu diff chạm giao diện**, ship kiểm thử UI — golden-diff `zenify visual check` (khi repo có `.znf/visual/routes.json`) rồi `znf:ui-verifier` đo overflow phần tử đã đổi và so màn hình với design Figma trong cache (hoặc một màn tham chiếu), liệt kê chỗ lệch. Chi tiết ở [Kiểm thử UI](/workflows/ui-testing) | Đọc kết quả, kể cả số liệu overflow nếu là UI |
| 5 | Review độc lập (gói ý định của `/znf:fix` và `/znf:hotfix` có dòng `Loop:`/`Regression:`) trên diff tính từ `git merge-base "$(zenify wt base)" HEAD` (xem [base thật của worktree](/concepts/base-ref-and-ports#wt-base)), nên commit mới trên base không hiện thành xoá giả. CRITICAL/HIGH vào vòng sửa, MEDIUM/LOW lên board | Đọc finding |
| Vòng sửa | Sửa hết finding mở trong một wave, chạy lại check liên quan, tối đa 2 vòng | Nếu còn mở sau vòng 2, ship dừng, không commit, và báo bạn (engine `project`: commit đã push từ trước, ship chỉ không mở PR) |
| 6 | Xác định thứ tự deploy (đa service) | Đọc thứ tự |
| 7 | Ghi board vào file, commit và push branch, mở PR với body gồm tóm tắt, thay đổi, cách kiểm, rủi ro merge (một chiều/hai chiều) (không chép SC, tên test hay dòng ledger) | Đọc board bằng `cat`, không đọc bản tóm tắt. Nhận PR URL |

Với engine review `project` (`zenify reviewer set project`, xem [Review và gate](/guides/review-and-gates)), thứ tự đổi: sau bước 4, ship commit, ghi note-commit release và push nhánh feature **trước** bước 5, vì reviewer của project đọc commit đã push. Vì commit làm đổi fingerprint, `zenify ui-verify check` chạy trước mỗi commit (kể cả khi đã quay về agent); check đỏ thì ship dừng và không commit. Mỗi vòng sửa commit, push rồi review lại; lỗi sai được decline trong lần gửi kế tiếp. Còn lỗi sau vòng 2 thì ship dừng và không mở PR (commit đã nằm trên nhánh). Bước 7 không ghi note-commit lần nữa và không push thêm khi `HEAD` vẫn là commit đã review cuối, nên PR mở đúng trên commit đó. Nhánh rỗng (detached), trùng nhánh base hoặc nằm trong `.claude/deploy-branches` thì ship không push mà review bằng agent; reviewer trả về lý do khác ngoài "commit này đã có lượt review" cũng quay về agent, và các lỗi đã decline được chuyển cho reviewer agent dạng `Declined: <tiêu đề> — <lý do>`. Một vòng đã quay về agent thì phần còn lại của lần ship dùng agent (vòng đó tính là một vòng sửa), và "HEAD khác commit đã review" cũng tính là một vòng.

Với engine `agent+project` (mặc định), bước 5 review bằng Claude trước, có vòng sửa riêng như `agent` (tối đa 2 vòng, còn lỗi thì dừng và không commit). Claude sạch thì ship chạy thứ tự của `project` ở trên (commit, note-commit release, push, gửi, vòng sửa riêng tối đa 2 vòng) cho cả nhánh. Đường `project` không chạy được thì ship không review lại toàn bộ bằng Claude, chỉ soát lại một lượt phần đã đổi sau lượt Claude (file hook sửa lúc commit, commit sau khi chạy lại kiểm tra, phần sửa của các vòng `project`), không đổi gì thì thôi: board ghi `project bỏ qua: <lý do>`, rồi ship commit, push và mở PR như `agent`. Board có hai dòng review; `Shippable: YES` khi dòng Claude sạch và dòng project sạch hoặc bỏ qua. Với stacked PR, lượt Claude chạy từng lớp như cũ; sau note-commit release, ship push mọi lớp bằng `gh stack push` (chưa mở PR), gửi từng lớp cho reviewer của project từ dưới lên (lớp trên so với lớp ngay dưới nó), và chỉ mở stack PR khi mọi lớp sạch hoặc bỏ qua.

### Gắn issue GitHub (tuỳ chọn)

Mặc định ship mở PR như trên. Khi bạn bật tính năng `github.issues`, phiên có dòng `features: github.issues on` (worker được giao việc nhận dòng `Features: github.issues on` trong brief) và ship gắn một issue GitHub trước khi mở PR. Bật bằng:

```bash
zenify feature github.issues on
```

Tắt bằng `zenify feature github.issues off`; `zenify feature` không đối số liệt kê trạng thái từng tính năng. Trạng thái nằm ở khóa `features:` trong `.zenify-overlay.yaml`.

Khi tính năng bật, ship tìm issue theo thứ tự: số issue bạn đưa trong phiên (kể cả dòng `Issue: <owner>/<repo>#N` trong brief giao worker), rồi issue nêu trong spec hoặc ledger SDD, rồi mới tạo mới. Trước khi tạo, ship kiểm trùng bằng `gh issue list --search` và `gh pr list --search` theo slug của branch; chỉ hai lệnh này quyết định, có hit thì ship dừng và hỏi bạn, kèm URL đầy đủ của từng hit. Issue mới được assign cho bạn (`--assignee @me`), tiêu đề lấy từ phần mô tả của tiêu đề PR, body lấy từ Problem trong Brief của spec, không gắn label; body được ghi ra file tạm rồi truyền qua `--body-file`, không bao giờ nhét văn bản tự do vào tham số shell trong ngoặc kép. Body PR có dòng `Closes #N` khi PR cùng repo với issue, `Closes <owner>/<repo>#N` khi PR ở repo khác (không dùng `Refs #N`). Nếu bạn nói không cần issue thì ship bỏ qua bước này và ghi lý do trong body PR.

- Base không phải default branch: issue chỉ tự đóng khi commit tới default branch, ship nói rõ điều này trong báo cáo.
- Stacked PR: một issue cho cả stack, `Closes #N` chỉ nằm trong body của PR lớp trên cùng.
- Ship báo mọi issue và PR bằng URL đầy đủ.

### Mã ticket trong tiêu đề PR

Khi tên branch có `zen-<n>` ở ranh giới slug (regex `(^|[/-])(zen|ops)-(\d+)(-|$)`, không phân biệt hoa thường, ví dụ `<user>/fix/zen-123-foo`; `frozen-12-x`, `citizen-3`, `dozen-5` không khớp; nhiều chỗ khớp thì lấy chỗ đầu tiên), ship đặt mã viết hoa ngay sau dấu hai chấm: `<type>(<scope>): ZEN-<n> <mô tả>` (hoặc `OPS-<n>`). Mã đó (nếu có) đứng đầu; ship cộng thêm mọi mã trong dòng `**Việc Plane:**` của spec/plan (`/cook`) hoặc phần `## Intent` của ship-pack (`/fix`, `/hotfix`), bỏ trùng (branch không có mã thì các mã trong dòng đó là mã của tiêu đề), nên tiêu đề có thể là `<type>(<scope>): ZEN-<a>, ZEN-<b> <mô tả>`; mã luôn ngay sau dấu hai chấm, không bao giờ ở cuối, và ship không quét `ZEN-n` ở chỗ khác (dòng `**Liên quan:**` không tính). Không có mã nào thì tiêu đề giữ nguyên, không cảnh báo. Với stacked PR, thân PR của mọi lớp trừ lớp trên cùng có dòng `Part of <KEY>-<n>` (ZEN hoặc OPS).

### Stacked PR

Khi plan có khối `## Stack`, ship đổi vài chỗ của luồng trên; plan không có khối này thì luồng một PR giữ nguyên.

- Bước 2-4 chạy một lần trên lớp trên cùng, nơi thấy cả stack.
- Bước 5 chạy riêng cho từng lớp, từ dưới lên: diff của lớp i tính từ lớp i-1 (lớp 1 tính từ base ref). Lớp nào quá lớn để review thì ship dừng và đề xuất tách lớp đó. Gói review của mỗi lớp chỉ mang các mục deferred/parked của task thuộc lớp đó; mục không gắn task nằm ở lớp trên cùng.
- Sửa một finding thuộc lớp thấp hơn thì kit sửa ở lớp đó, `gh stack rebase --upstack`, rồi review lại lớp đó và các lớp trên. Rebase conflict thì kit abort, không tự giải, không push và báo bạn.
- Bước 7 ghi một dòng gate log cho cả lần ship và điền board trước khi push gì; board có một dòng mỗi lớp, ban đầu là `<pending>`. Có ❌ thì ship dừng và không push. Board xanh thì ship mở stack bằng `gh stack submit --auto --open` (thay cho push và `gh pr create`), rồi đặt title cho từng PR theo dòng của lớp đó trong khối `## Stack` của plan và body ghi `lớp i/N`, sau cùng thay `<pending>` bằng URL PR.

Bạn merge stack từ dưới lên; merge PR N thì mọi PR chưa merge bên dưới nó cũng được merge theo. Agent không merge và không chạy `gh stack merge`.

## Kết quả

| Artifact | Nội dung |
|---|---|
| Board | `${TMPDIR:-/tmp}/ship-board-<fp10>.md`. Mọi dòng ✅/❌ kèm fingerprint. Đọc bằng `cat`, không tóm tắt |
| PR | Mở, chưa merge. Plan có `## Stack`: một PR mỗi lớp, từ dưới lên |

## Sau khi mở PR: `--watch`

`/znf:ship --watch` gọi `znf:ci-watch` sau khi mở PR. Khi feature `track` bật (`zenify feature track on`), ship coi như luôn có `--watch` và truyền id track cho ci-watch để ghi kết quả CI vào sổ (`zenify track ci`). Ngoài chờ CI xanh, ci-watch còn chờ PR ở trạng thái CLEAN (CI xanh chưa đủ: review bắt buộc, review thread và check của app khác vẫn có thể chặn merge). Khi CLEAN, nó in URL PR đầy đủ và lệnh để bạn tự chạy: `! gh pr merge -R <owner/repo> <n> --merge`. Bị chặn thì nó liệt kê review thread chưa resolve (hoặc check bắt buộc đang đỏ) rồi dừng; ci-watch không resolve thread và không merge. Xem [`ci-watch`](/reference/skills/ci-watch).

Sau khi mở PR, ship gọi [`znf:pr-review`](/reference/skills/pr-review) cho từng PR; bạn cũng gọi tay được skill này trên một PR có sẵn (`/znf:pr-review <số PR hoặc link>`). Nếu `CLAUDE.md` của project có dòng `PR review check:`, skill chờ đúng check review đó trên commit vừa push (tối đa 30 phút), đọc lại code trước khi sửa, sửa mọi finding blocking trong một commit mỗi vòng (finding sai thì decline kèm bằng chứng), tối đa 3 vòng, và chỉ chờ CI (như trên) khi check review đã xanh. Sau 3 vòng vẫn đỏ thì skill dừng và báo các finding còn mở. Không có dòng đó thì ship báo URL PR rồi dừng như cũ.

Dòng khai báo có thể nêu thêm tên tool để chờ kết quả, để decline và để chấm lại. Khi phiên có đủ các tool đó, skill trao đổi với bot qua tool và không đăng gì lên PR; bot tự đăng báo cáo từng lượt. Thiếu tool thì skill dùng comment như trước, và sau mỗi lần push nó trả lời các review thread đã xử lý, resolve thread do bot mở (thread do người mở thì chỉ trả lời).

Lệnh `gh pr merge` chỉ được in ra khi check review đã xanh trên commit cuối hiện tại của PR; chưa xanh thì ci-watch và pr-review chỉ báo URL.

## Quyết định thuộc về bạn

- Merge PR. Ship không tự merge, kể cả PR nó vừa mở.
- Xử lý finding còn mở sau vòng sửa thứ 2. Ship dừng và báo lại, không tự quyết.

## Ví dụ

PR của chính site tài liệu này do ship mở, ở bước cuối của lần chạy `/znf:cook` xây site.

## Lỗi thường gặp

| Tránh | Nên làm |
|---|---|
| Bỏ verify vì review sạch | Board phải đủ dòng: lint, build, contract gate, verify hành vi, review. Tất cả bắt buộc |
| Merge vì CI xanh | Đọc board trước. CI xanh không thay thế review độc lập hay verify hành vi trong board |

## Xem thêm

[`/reference/skills/ship`](/reference/skills/ship), [Gate fail-open](/concepts/gate-fail-open), [Chọn workflow](/workflows/)

<!-- Nguồn (cho người bảo trì, không hiển thị):
- internal/plugin/assets/znf/skills/ship/SKILL.md @ b296ca1
- Ví dụ: PR docs site từ plan 2026-09-14-kit-docs-site
-->
