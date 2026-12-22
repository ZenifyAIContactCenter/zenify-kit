---
summary: Cài daemon thành service của user (systemd trên Linux, launchd trên macOS) và chạy ngay.
---
## Khi nào dùng

Một lần sau `zenify agent register`, để máy tự nhận job khi đăng nhập và tự chạy lại khi daemon lỗi. Linux ghi `~/.config/systemd/user/zenify-agent.service` rồi `systemctl --user enable --now zenify-agent`; macOS ghi `~/Library/LaunchAgents/vn.zenify.agent.plist` rồi `launchctl bootstrap gui/<uid>`.

## Kết quả

Ghi `PATH` của shell đang chạy lệnh vào service (để service tìm thấy `claude`, `tmux`, `gh` cài ở `~/.local/bin`...), và truyền `--manifest`/`--overlay` (đường dẫn tuyệt đối) cho `agent serve` nếu bạn đưa vào. In đường dẫn file service. Chưa đăng ký máy thì in cảnh báo (service vẫn cài, chờ tới khi `register`). Hệ điều hành khác bị từ chối.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--manifest` | File manifest có `broker:` quyết định broker. Mặc định là manifest nhúng sẵn trong binary, không bao giờ là file trong thư mục hiện tại. |
| `--overlay` | File overlay cá nhân. Mặc định là `<workspace>/.zenify-overlay.yaml` (overlay không đổi `broker:`, chỉ đổi đường dẫn repo). |

## Ví dụ

```bash
zenify agent install
```
