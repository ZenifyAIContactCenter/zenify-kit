---
summary: Xoá một env (Application, namespace, volume và secret OpenBao); `--orphans` xoá mọi env không còn worktree. Mặc định chỉ preview.
---
## Khi nào dùng

Khi một worktree đã xong và bạn muốn giải phóng env của nó (`znf:sweep` tự làm việc này trên devbox sau khi xoá worktree), hoặc dọn các env mồ côi.

## Kết quả

Không có `--apply` lệnh chỉ in `would delete application env-<slug> and namespace env-<slug> (and its volumes) and its openbao policy, role and kv env/<slug>/; rerun with --apply`, hoặc `no env <slug>` khi env không có; không xoá gì. Có `--apply` lệnh giữ khoá `~/.zenify/infra/infra.lock`, rồi xoá trong OpenBao mọi KV dưới `env/<slug>/` (kể cả trong thư mục con, gồm biến đặt bằng `zenify infra env set`), role `auth/kubernetes/role/env-<slug>` và policy `env-<slug>` (cái nào đã mất thì bỏ qua; cluster chưa cài hoặc chưa khởi tạo OpenBao thì bỏ cả bước này; OpenBao đã cài mà chưa trả lời được, hoặc mất Secret `openbao-root`, thì `rm` dừng trước khi xoá Application để chạy lại được), xoá Application `env-<slug>` (cascade) rồi namespace, xoá thư mục `~/.zenify/infra/envs/<slug>` (file accounts E2E của env, thiếu thì bỏ qua), và in `removed env <slug>`. Chạy lại khi env đã mất thì in `no env <slug>`, không lỗi. Env `base` bị từ chối (thoát mã 2): gỡ bằng `zenify infra down --local`. `rm` không ghi `state.json`.

`--orphans` không nhận slug: tính tập env không còn thư mục `.worktrees/<slug>` (cùng định nghĩa với cột `orphan` của `ls`) và xử lý từng env như trên; không có env mồ côi thì in `no orphan env`. Image trong registry nội bộ chưa được dọn cùng env.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--local` | Bắt buộc: nhắm devbox k3s cục bộ. |
| `--apply` | Xoá thật. Mặc định chỉ preview. |
| `--orphans` | Xoá mọi env không còn worktree (không nhận slug). |

## Ví dụ

```bash
zenify infra rm my-feature --local
zenify infra rm my-feature --local --apply
zenify infra rm --orphans --local --apply
```
