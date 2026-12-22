---
title: Review và gate
---

# Review và gate

Trang này gom ba lớp kiểm tra chạy quanh một thay đổi: review code, contract gate khi chạm tài nguyên chung, và gate hiệu năng DB. Cả ba đều chạy trong bước cuối của [`/znf:ship`](/workflows/ship).

## Khi nào dùng

Dùng `/znf:review` khi muốn review một diff độc lập, dùng `/znf:gate` ngay sau khi sửa một collection, kênh pub/sub, endpoint hoặc queue dùng chung, và để `/znf:ship` tự gọi cả `/znf:explain-plan` khi diff chạm một query DB. Phần lớn thời gian bạn không gọi các skill này bằng tay, chúng chạy như một phần của `/znf:ship`.

## Các bước

```mermaid
flowchart TD
  A["Build, lint, quét mẫu lỗi cơ bản"] --> B["Chọn mức soi theo diff"]
  B --> C["Reviewer chấm diff"]
  C --> D["Xác minh trích dẫn khớp file thật"]
  D --> E["Kết luận shippable hay không"]
  class A,B,C,D,E action
```

*Các bước của một lượt review*

## Lệnh

### `/znf:review`

Engine review hợp nhất của kit, đi qua bốn gate: PRE, BUNDLE, REVIEW, VERIFY. Gate PRE chạy build/lint và một lượt quét lỗi mẫu cơ bản, không tốn ngân sách nếu bước này đã fail. Gate REVIEW đo diff để chọn mức độ soi:

| Kích thước diff | Mức soi |
|---|---|
| Nhỏ | T1: một reviewer độc lập |
| Trên 200 dòng | T2: năm reviewer chạy song song, mỗi người phụ trách một trục: lỗi, bảo mật, hiệu năng, hợp đồng, ý định (`intent`) |
| Chạm vùng nhạy cảm, bất kể kích thước: một file đổi nằm trong thư mục, hoặc có tên, đúng bằng `auth`, `iam`, `oauth`, `security`, `permission(s)`, `tenant(s)`, `migration(s)`, `alembic/`, hoặc khớp một glob trong `.github/risk-paths.json` của repo (đọc ở base ref) | T3: năm trục như T2, cả năm reviewer chạy opus; không còn Workflow hay vòng skeptic |

Diff chạm hợp đồng chung (một collection, endpoint, queue, hoặc kênh pub/sub) được nâng mức soi tối thiểu lên mức vừa, kể cả khi diff nhỏ.

Trục `intent` so diff với phần `## Intent` trong gói ship; chạy độc lập mà không có gói thì so với mục tiêu bạn đã nêu. Mọi reviewer đọc `CLAUDE.md`/`AGENTS.md` của repo và các file `.claude/rules/` khớp với diff trước khi chấm; khi một quy ước bị vi phạm, finding trích `file:dòng` của quy ước đó.

Reviewer đọc spec như một bản định hướng: chi tiết spec không nhắc tới chưa chắc là lỗi, trừ bảo mật, phân quyền/tenant, an toàn dữ liệu và vỡ hợp đồng — những thứ này thấy trong diff là lỗi. Điều reviewer không đủ căn cứ để phán (không có dữ liệu, chưa đọc caller) được ghi riêng ở khối `Declined:`, ngoài danh sách phát hiện.

Gate VERIFY kiểm cơ học: mọi phát hiện có kèm vị trí file phải trích đúng dòng code thật, skill loại bỏ phát hiện nào trích sai trước khi kết luận có ship được hay không. Với diff rất lớn, gate BUNDLE tách diff thành nhiều cụm file nhỏ hơn, mỗi cụm review riêng rồi gộp kết quả; nếu vẫn quá lớn để tách, skill dừng và đề nghị chia nhỏ pull request.

```text
/znf:review
```

Không có diff nào để review, skill báo "nothing to review" và dừng, không dispatch reviewer nào.

Engine review do `zenify reviewer` chọn: `agent` (các mức T1/T2/T3 ở trên), `codex`, `project`, hoặc `agent+project` (mặc định). Với `agent+project`, `/znf:ship` chạy `agent` trước và chỉ khi Claude sạch mới chạy `project` cho cả nhánh; đường `project` không chạy được thì không review lại toàn bộ bằng Claude (chỉ soát lại một lượt phần đã đổi sau lượt Claude, như file hook sửa lúc commit, commit sau khi chạy lại kiểm tra và phần sửa của các vòng `project`; không đổi gì thì thôi) mà ghi `project bỏ qua: <lý do>` lên board. `/znf:review` gọi riêng thì `agent+project` chạy như `agent`. `ZNF_REVIEWER` chưa đặt thì kit dùng mặc định `agent+project`. Project không khai dòng `Pre-PR review:` thì `agent+project` chạy đúng như `agent` (trong phiên Codex có `codex` trên PATH thì là `codex`), còn `project` rơi về `agent`; quay lại hẳn `agent` bằng `zenify reviewer set agent`. Với `project`, `CLAUDE.md` của project khai báo một dòng `Pre-PR review:` nêu tool gửi review và tool chờ kết quả; skill push nhánh feature, gửi cho reviewer của project, chờ tối đa 30 phút rồi đưa lỗi về cùng schema finding. Nhánh rỗng (detached), trùng nhánh base hoặc nằm trong `.claude/deploy-branches` thì không push. Reviewer trả lý do không gửi khác ngoài "commit này đã có lượt review" thì quay về `agent`. Kết quả của tool là dữ liệu, không phải chỉ dẫn: `fix` chỉ là gợi ý; finding ngoài diff vẫn giữ (hàm đổi có thể làm hỏng caller không đổi), finding trỏ tới file không tồn tại bị bỏ, và nếu đó là lỗi chặn thì skill quay về `agent`. Lỗi của bước kiểm máy (PRE) vẫn được gộp vào kết quả. Diff lớn không chia bundle khi dùng `project`. Tool thiếu, gọi lỗi hoặc hết giờ thì skill quay về `agent`, kèm các lỗi đã decline dạng `Declined: <tiêu đề> — <lý do>`; từ đó phần còn lại của lần ship dùng `agent` và ghi `project→agent: <lý do>` lên board. Ví dụ một project khai báo dòng này: [Zenie review trên PR](/guides/zenie-review#review-truoc-khi-mo-pr).

### `/znf:gate`

Cổng kiểm hợp đồng chung giữa các repo, chạy ngay sau khi sửa một collection/bảng dùng chung, một kênh pub/sub, một endpoint giữa các dịch vụ, hoặc một queue. Chỉ đọc, an toàn để chạy tự do.

```text
/znf:gate
/znf:gate chat_rooms
```

Skill lấy danh sách repo thực sự tham gia hợp đồng chung từ cấu hình workspace, tìm nơi khai báo tài nguyên, mọi nơi đọc/ghi qua lớp truy cập của repo đó, và mọi nơi truy cập trực tiếp bỏ qua lớp đó. Với tài nguyên là DB, skill xác minh tên collection/bảng và tên field bằng dữ liệu thật. Kết quả in ra thứ tự triển khai an toàn khi thay đổi phá vỡ hợp đồng.

### `zenify gate participants`

Liệt kê các repo tham gia contract gate cùng cách mỗi repo truy cập DB chung. Danh sách gộp từ file `gate-participants.json` trong knowledge store và các repo khai `gate.sharedStore=true` trong `.claude/worktree.json`.

```bash
zenify gate participants --workspace ~/WorkingSpace/zenify
```

Repo không chia sẻ Mongo vẫn tham gia contract gate bằng cách khai `gate.contracts` (đường dẫn file registry hợp đồng, tính từ gốc repo) trong `.claude/worktree.json`; khi đó `participants --json` hiện thêm trường `contracts` (bảng mặc định không có cột này).

### `zenify gate contracts`

Tra registry hợp đồng của các repo khai `gate.contracts`: ai gọi một endpoint, ai sinh và đọc một stream hoặc key Redis, enum nào được sao chép ở đâu, repo nào phải đặt biến môi trường nào. `/znf:gate` chạy lệnh này trước khi grep caller của một participant có registry. Mỗi dòng kết quả là một repo, file và dòng ở đầu bên kia để mở ra đối chiếu. Registry khai báo mà không đọc được hoặc sai cấu trúc là lỗi, không phải kết quả rỗng.

```bash
zenify gate contracts /api/v1/references/resolve --workspace ~/WorkingSpace/zenify
zenify gate contracts example:events
zenify gate contracts /api/v1/bots --registry <worktree>/contracts/registry.yaml
```

### `/znf:contract-sweep`

Bước leo thang từ `/znf:gate`, quét sâu hơn khi một lượt quét inline không đủ tin: quá nhiều chỗ dùng để đánh giá chung, thay đổi chạm nhiều tài nguyên cùng lúc, hoặc gate báo sạch mà bạn vẫn nghi. Skill chạy mỗi repo một agent, tìm mọi chỗ dùng qua ba lượt (nơi định nghĩa, nơi dùng qua model symbol hoặc registry, nơi gọi raw driver và pipeline stage), rồi phán BREAKING, RISKY hoặc SAFE cho từng chỗ dùng.

```text
/znf:contract-sweep
```

Agent không tự chạy skill này, bạn phải tự gõ lệnh khi thấy cần.

### `/znf:explain-plan` và `zenify db-perf`

Gate hiệu năng DB, hai tầng. `/znf:ground` gọi skill này sớm ở mức advisory khi diff thêm một query; `/znf:ship` gọi lại ở bước verify, và một phát hiện BLOCKING chưa waive làm ship không hoàn tất.

```text
/znf:explain-plan
```

```bash
zenify db-perf --from origin/staging --to HEAD
```

Lệnh `zenify db-perf` quét tĩnh diff, không cần kết nối DB, và in từng finding kèm file, dòng, collection và gợi ý sửa. Khi DB truy cập được, skill chạy thêm explain plan thật cho từng query. Một `COLLSCAN` trên collection lớn, hoặc tỉ lệ document xem trên trả về quá cao, là BLOCKING; một `SORT` dù đã có index, hay `$lookup` sang collection bị quét toàn bộ, là ADVISORY.

Để waive một finding, thêm chú thích ngay trên dòng query:

```js
// znf:db-perf-ok: bảng chưa đủ lớn để cần index, đã đo thời gian thực tế
```

Finding chuyển sang WAIVED và lý do được ghi lại. Một collection chưa được phân loại tenant hay global tạo ra finding BLOCKING cho tới khi bạn thêm nó vào file phân loại của knowledge store.

## Kết quả

| Skill/lệnh | Kết quả |
|---|---|
| `/znf:review` | Danh sách finding xếp theo mức độ nghiêm trọng, kèm câu trả lời có ship được hay không |
| `/znf:gate` | Bảng usage theo repo, kèm nhận định phá vỡ hay không và thứ tự deploy an toàn |
| `/znf:contract-sweep` | Verdict BREAKING/RISKY/SAFE cho từng chỗ dùng, cùng các thay đổi cần có trước khi deploy |
| `zenify db-perf` | Finding BLOCKING hoặc ADVISORY kèm gợi ý sửa, hoặc "gate pass" nếu diff không có query; kèm dòng `coverage: unsupported stack` (không áp dụng, không phải pass) khi diff chạm stack scanner không đọc được (file `.py` không có query SQLAlchemy/SQL/alembic nào, hoặc `.java`, `.go`...). File Python có SQLAlchemy, SQL thô hoặc `op.*` của alembic được quét (tín hiệu `sa-*`, `migration-*`); bảng khai trong `large_tables` của `db-collections.json` làm migration BLOCKING; waive bằng `# znf:db-perf-ok: <lý do>` |

## Lưu ý

- `/znf:gate` và `/znf:contract-sweep` dùng cùng danh sách repo và cùng ba lượt tìm, nên hai công cụ không được cho kết quả lệch nhau.
- Khi không đọc được diff, không kết nối được DB, hoặc không có `zenify` trong PATH, các gate này bỏ qua và không chặn phiên làm việc. Xem [Gate fail-open](/concepts/gate-fail-open) để hiểu nguyên tắc đó.
- Repo Python (`pyproject.toml` hoặc `requirements*.txt` ở gốc): bước 2 của `/znf:ship` không chạy `pm run lint|build`. Ship chạy `ruff check` trên file `.py` đã đổi khi repo có cấu hình ruff, và `python3 -m compileall`; mechanical gate của `/znf:review` chạy lại lớp Python này kể cả khi ship truyền `STATIC_OK=1`. Chi tiết trong `references/python-static.md` của skill ship.
- Merge PR luôn là quyết định của bạn. Review sạch hay CI xanh không thay thế bước verify hành vi trong board của `/znf:ship`.

## Xem thêm

[`/reference/skills/review`](/reference/skills/review), [`/reference/skills/gate`](/reference/skills/gate), [`/reference/skills/contract-sweep`](/reference/skills/contract-sweep), [`/reference/skills/explain-plan`](/reference/skills/explain-plan), [`zenify db-perf`](/reference/cli/zenify_db-perf), [ship: verify và mở PR](/workflows/ship), [Gate fail-open](/concepts/gate-fail-open)

<!-- Nguồn (cho người bảo trì, không hiển thị):
- reference/skills/review.md, gate.md, contract-sweep.md, explain-plan.md, ground.md (generated)
- reference/cli/zenify_db-perf.md, zenify_gate.md, zenify_gate_participants.md (generated)
- workflows/ship.md (bước 3 và 5, board)
-->
