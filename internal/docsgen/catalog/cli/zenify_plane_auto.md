---
summary: Tự tạo việc Plane ở project repo khai báo và in key; lỗi thì bỏ qua, thoát 0.
---
## Khi nào dùng

Skill `cook` và `fix` gọi khi bắt đầu một việc mà yêu cầu chưa có key Plane, trong repo khai báo `plane.project` ở `.claude/worktree.json`. Lệnh tạo việc ở project đó, gắn các label repo khai báo (ví dụ `product/lumi`) cộng `--label` thêm, rồi in đúng một dòng key (ví dụ `AI-57`).

## Kết quả

Repo không khai báo `plane` thì không làm gì và không in gì. Không có PAT, Plane lỗi hoặc project không tồn tại thì in một dòng `plane: auto-create skipped: <lý do>` ra stderr, stdout trống, thoát 0: không bao giờ chặn công việc.

## Ví dụ

```bash
KEY=$(zenify plane auto "Sửa replay eval" --description "Lý do và yêu cầu" --repo repos/lumi-agent)
```
