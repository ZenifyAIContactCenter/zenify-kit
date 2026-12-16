---
summary: In project Plane, các key hợp lệ và label mà repo khai báo, dạng JSON.
---
## Khi nào dùng

Skill cần biết repo dùng key Plane nào trước khi đọc việc hoặc đặt slug `wt new`. Lệnh đọc `plane` trong `.claude/worktree.json` của repo (`--repo`, mặc định git root của thư mục hiện tại).

## Kết quả

Một dòng JSON `{"project":"AI","keys":["ZEN","OPS","AI"],"labels":["product/lumi"]}`. Repo không khai báo thì `project` rỗng và `keys` là `["ZEN","OPS"]`.

## Ví dụ

```bash
zenify plane declared --repo repos/lumi-agent
```
