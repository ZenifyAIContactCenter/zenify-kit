---
summary: Đặt, xoá và liệt kê biến `.env` của một repo trong OpenBao của env (`env/<slug>/<repo>`).
---
## Khi nào dùng

Khi app của một env cần thêm hoặc đổi biến `.env` (feature flag, key bên thứ ba...) mà không sửa chart. Pod của repo có injector OpenBao đọc KV `env/<slug>/<repo>` thành file `/vault/secrets/.env` lúc khởi động, nên đổi giá trị xong phải restart pod; `set` và `unset` tự làm việc đó.

## Kết quả

Ba lệnh con `set`, `unset`, `ls` cùng nhận `--local` (bắt buộc), `--app <repo>` (bắt buộc; repo phải có ít nhất một app `openbaoEnv: true` trong `envApps[]` của `infra.json`, không thì thoát mã 2 với `repo <repo> has no app with openbaoEnv in infra.json`) và `--slug` (mặc định là worktree hiện tại; ngoài worktree thì phải truyền `--slug`, kể cả `base`). Key phải khớp `^[A-Za-z_][A-Za-z0-9_]*$`; `ZNF_ENV` là key của kit nên bị từ chối. Không lệnh nào in giá trị ra màn hình hay trong lỗi, trừ `ls --reveal`; giá trị đi vào OpenBao qua stdin, không qua đối số dòng lệnh. Cluster chưa có OpenBao (chưa chạy lại `up`) thì lệnh dừng và nhắc `zenify infra up --local`; env chưa có KV thì nhắc deploy env trước.

## Ví dụ

```bash
zenify infra env set FEATURE_X=true --local --app contact-center-be
zenify infra env ls --local --app contact-center-be --slug my-feature
zenify infra env unset FEATURE_X --local --app contact-center-be
```
