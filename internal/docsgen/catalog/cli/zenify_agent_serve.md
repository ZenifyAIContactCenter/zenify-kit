---
summary: Chạy daemon của seat: long-poll zenie lấy job, mở phiên Claude Code trong worktree riêng và báo kết quả về.
---
## Khi nào dùng

Thường do service của `zenify agent install` chạy; chạy tay trong terminal khi cần xem log. Cần máy đã `register`, có `tmux`, `claude` (đã đăng nhập) và `gh` trên PATH. Thiếu thứ gì thì daemon không gọi zenie, ghi lý do vào `~/.zenify/agent/state.json` (xem bằng `zenify agent status`) và thử lại sau 60 giây.

## Kết quả

Mỗi job tạo worktree dưới `<workspace>/worktrees/<repo>-zen-<n>-<run>` (vị trí repo lấy từ manifest và overlay), rồi mở `tmux` session `zenie-<run_id>` chạy `claude --remote-control` với prompt của job. Rảnh thì nhận mọi job, bận thì chỉ nhận job đã ghim cho máy này. Báo `job_report` khi phiên có kết quả; `await` giữ máy bận chờ câu trả lời, các kết quả khác trả máy về trạng thái rảnh. Phiên chết không báo, hoặc quá hạn của job, thì trả job lại cho zenie (`job_release`). Sandbox bật khi máy cho phép, ngược lại tắt và ghi lý do vào state. Dừng bằng Ctrl+C hoặc SIGTERM; phiên `tmux` đang chạy được giữ nguyên.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--workspace` | Thư mục workspace. Mặc định là workspace `zenify up` áp dụng lần cuối. |
| `--manifest` | File manifest có `broker:` quyết định broker. Mặc định là manifest nhúng sẵn trong binary, không bao giờ là file trong thư mục hiện tại. |
| `--overlay` | File overlay cá nhân. Mặc định là `<workspace>/.zenify-overlay.yaml` (overlay không đổi `broker:`, chỉ đổi đường dẫn repo). |

## Ví dụ

```bash
zenify agent serve
```
