---
summary: Dừng và gỡ service của daemon; các phiên tmux đang chạy được giữ nguyên.
---
## Khi nào dùng

Khi không muốn máy này nhận job nữa mà vẫn giữ đăng ký (dùng `pause` nếu chỉ tạm dừng nhận job), hoặc trước khi cài lại.

## Kết quả

Chạy `systemctl --user disable --now zenify-agent` (Linux) hoặc `launchctl bootout gui/<uid>` (macOS) rồi xoá file service. Lỗi của launchd/systemd chỉ được bỏ qua khi service vốn chưa được nạp (`not loaded`, `No such process`); lỗi khác được trả về và lệnh không in `stopped`.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--manifest` | File manifest có `broker:` quyết định broker. Mặc định là manifest nhúng sẵn trong binary, không bao giờ là file trong thư mục hiện tại. |
| `--overlay` | File overlay cá nhân. Mặc định là `<workspace>/.zenify-overlay.yaml` (overlay không đổi `broker:`, chỉ đổi đường dẫn repo). |

## Ví dụ

```bash
zenify agent stop
```
