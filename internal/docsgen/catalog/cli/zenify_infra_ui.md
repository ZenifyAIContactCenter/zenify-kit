---
summary: Mở UI OpenBao của staging qua port-forward tạm, giữ tới khi Ctrl-C.
---
## Khi nào dùng

Khi cần sửa thứ mà CLI không sửa được (file config, giá trị `.env` nhiều dòng, giá trị có dấu `'`) hoặc xem lại phiên bản cũ của một path.

## Kết quả

Chỉ chạy ở context staging (`zenify infra context staging` hoặc `--stg`); ở local lệnh thoát mã 2 với `ui is only available in the staging context`. Lệnh dùng kubeconfig staging (xem [Env staging](/guides/staging-env)), port-forward tới OpenBao, in URL UI, phương thức đăng nhập Userpass cùng tên user, và gợi ý `ssh -L <port>:127.0.0.1:<port> <host>` khi bạn mở từ máy khác, rồi mở trình duyệt. Mở trình duyệt lỗi thì chỉ cảnh báo. Ctrl-C đóng port-forward và thoát 0; `kubectl` tự thoát giữa chừng thì lệnh thoát khác 0 kèm lỗi của nó.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--stg` | Nhắm staging, bất kể context đã lưu. |
| `--local` | Nhắm devbox; `ui` chưa hỗ trợ nên lệnh báo lỗi. |
| `--kubeconfig` | File kubeconfig staging. |
| `--port` | Cổng local. Mặc định là cổng OpenBao khai trong manifest. |
| `--no-open` | Không mở trình duyệt. |

## Ví dụ

```bash
zenify infra ui --stg
zenify infra ui --stg --port 18200 --no-open
```
