---
summary: Xem seat, trạng thái poll và job đang chạy của máy này.
---
## Khi nào dùng

Khi cần biết daemon có đang poll không, vì sao không (thiếu `tmux`, `claude`, `gh`...), sandbox bật hay tắt, và lệnh để vào phiên đang chạy. Lệnh đọc `~/.zenify/agent/state.json` do daemon ghi, không gọi mạng.

## Kết quả

In tên và id seat, `polling`, `sandbox`, job đang chạy kèm worktree và lệnh `tmux attach -t zenie-<run_id>`. Không bao giờ in secret. State cũ hơn 16 phút được đánh dấu stale (daemon có thể đã dừng).

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--manifest` | File manifest có `broker:` quyết định broker. Mặc định là manifest nhúng sẵn trong binary, không bao giờ là file trong thư mục hiện tại. |
| `--overlay` | File overlay cá nhân. Mặc định không có; overlay không đổi `broker:`. |

## Ví dụ

```bash
zenify agent status
```
