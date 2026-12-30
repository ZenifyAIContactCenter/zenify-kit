---
summary: Đặt, xoá và liệt kê biến `.env` của app trong OpenBao, trên env local hoặc trên staging.
---
## Khi nào dùng

Khi app cần thêm hoặc đổi biến `.env` (feature flag, key bên thứ ba...) mà không sửa chart. Trên devbox, pod của repo có injector OpenBao đọc KV `env/<slug>/<repo>` thành file `/vault/secrets/.env` lúc khởi động, nên đổi giá trị xong phải restart pod; `set` và `unset` tự làm việc đó.

## Kết quả

Ba lệnh con `set`, `unset`, `ls` chạy ở devbox hoặc staging theo thứ tự: cờ `--local`/`--stg`, rồi context đã lưu bằng [`zenify infra context`](/reference/cli/zenify_infra_context), rồi `local`. Cách dùng ở staging xem [Env staging](/guides/staging-env).

Ở local, ba lệnh nhận `--app <repo>` (bắt buộc; repo phải có ít nhất một app `openbaoEnv: true` trong `envApps[]` của `infra.json`, không thì thoát mã 2 với `repo <repo> has no app with openbaoEnv in infra.json`) và `--slug` (mặc định là worktree hiện tại; ngoài worktree thì phải truyền `--slug`, kể cả `base`). Key phải khớp `^[A-Za-z_][A-Za-z0-9_]*$`; `ZNF_ENV` là key của kit nên bị từ chối. Không lệnh nào in giá trị ra màn hình hay trong lỗi, trừ `ls --reveal`; kit gửi giá trị vào pod OpenBao qua stdin của `kubectl exec`. Riêng giá trị gõ trong `env set KEY=VALUE` là đối số dòng lệnh, nên hiện trong shell history và danh sách process của máy: với secret, dùng `env set KEY` (hỏi ẩn) hoặc `KEY=-` (stdin). Cluster chưa có OpenBao (chưa chạy lại `up`) thì lệnh dừng và nhắc `zenify infra up --local`; env chưa có KV thì nhắc deploy env trước.

## Ví dụ

```bash
zenify infra env set FEATURE_X=true --local --app shop-api
zenify infra env ls --local --app shop-api --slug my-feature
zenify infra env unset FEATURE_X --local --app shop-api
zenify infra env ls --stg --app shop-api
```
