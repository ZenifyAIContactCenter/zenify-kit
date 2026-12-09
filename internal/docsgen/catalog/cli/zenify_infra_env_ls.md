---
summary: Liệt kê key trong KV OpenBao `env/<slug>/<repo>`; giá trị ẩn là `***` trừ khi có `--reveal`.
---
## Khi nào dùng

Khi muốn xem env đang có những biến `.env` nào trong OpenBao.

## Kết quả

Mỗi dòng `KEY=***` theo thứ tự tên (bỏ `ZNF_ENV` của kit); `--reveal` in giá trị thật. `--json` in một object `{"slug","app","keys":{...}}` với cùng quy tắc ẩn giá trị. KV chưa có thì lệnh dừng và nhắc deploy env trước.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--local` | Bắt buộc: nhắm devbox k3s cục bộ. |
| `--app` | Bắt buộc: repo của biến; phải có app `openbaoEnv: true` trong `infra.json`. |
| `--slug` | Slug của env. Mặc định là worktree hiện tại. |
| `--json` | In JSON thay cho dòng `KEY=value`. |
| `--reveal` | In giá trị thật thay cho `***`. |

## Ví dụ

```bash
zenify infra env ls --local --app contact-center-be
zenify infra env ls --local --app contact-center-be --slug base --json --reveal
```
