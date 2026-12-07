---
summary: Liệt kê các env trên devbox k3s cục bộ kèm profile, trạng thái sync/health, URL web và env mồ côi.
---
## Khi nào dùng

Để biết devbox đang chạy những env nào, env nào còn dùng và env nào nên dọn.

## Kết quả

Mỗi env một dòng: `<slug>  <profile>  <sync>/<health>  <url web>`, thêm `orphan` ở cuối nếu env mồ côi. Env mồ côi là env không còn thư mục `.worktrees/<slug>` trong bất kỳ repo nào của workspace; env `base` không bao giờ mồ côi. `rm --orphans` xoá đúng những env này. Profile của env đọc từ annotation `zenify.dev/profile` trên Application gốc, thiếu thì dùng profile đã lưu. Với `--json` lệnh in một mảng `[{slug, profile, sync, health, url, orphan}]`. Lệnh chỉ đọc.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--local` | Bắt buộc: nhắm devbox k3s cục bộ. |
| `--json` | In mảng JSON thay cho bảng chữ. |

## Ví dụ

```bash
zenify infra ls --local
zenify infra ls --local --json
```
