---
summary: Liệt kê biến trong OpenBao của env local hoặc của app trên staging; giá trị ẩn là `***` trừ khi có `--reveal`.
---
## Khi nào dùng

Khi muốn xem env đang có những biến `.env` nào trong OpenBao.

## Kết quả

Mỗi dòng `KEY=***` theo thứ tự tên (bỏ `ZNF_ENV` của kit); `--reveal` in giá trị thật. `--json` in một object `{"slug","app","keys":{...}}` với cùng quy tắc ẩn giá trị. KV chưa có thì lệnh dừng và nhắc deploy env trước.

Ở staging, lệnh đọc KV của app: kiểu từng biến và kiểu file `.env` in `KEY=***`, path chứa file config chỉ in tên field. `--json` in `{"context":"staging","app","path","kind","keys"}` với `kind` là `dotenv`, `per-key` hoặc `config`. File `.env` có giá trị nhiều dòng thì lệnh báo lỗi và chỉ sang `zenify infra ui`. Path chưa có thì lệnh báo lỗi, không tạo mới. `--reveal` in secret thật ra màn hình.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--local` | Nhắm devbox k3s cục bộ. Không bắt buộc: là mặc định khi context không phải `staging`. |
| `--stg` | Nhắm staging. |
| `--app` | Bắt buộc. Local: repo của biến, phải có app `openbaoEnv: true` trong `infra.json`. Staging: tên app. |
| `--slug` | Chỉ local: slug của env. Mặc định là worktree hiện tại. |
| `--kubeconfig` | Chỉ staging: file kubeconfig. |
| `--kv` | Chỉ staging: tên KV path khi khác tên app. Mặc định bằng `--app`. |
| `--field` | Chỉ staging: field chứa cả file `.env`. Mặc định `.env`. |
| `--json` | In JSON thay cho dòng `KEY=value`. |
| `--reveal` | In giá trị thật thay cho `***`. |

## Ví dụ

```bash
zenify infra env ls --local --app shop-api
zenify infra env ls --local --app shop-api --slug base --json --reveal
zenify infra env ls --stg --app shop-api
```
