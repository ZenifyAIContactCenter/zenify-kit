---
summary: Hook PreToolUse của phiên job: chặn ghi file ngoài worktree, thư mục git chung, out và await của run.
---
## Khi nào dùng

Không chạy tay: `zenify agent serve` đặt lệnh này vào file settings của từng phiên, khớp các tool Edit/Write/MultiEdit/NotebookEdit. Danh sách thư mục được ghi nằm trong `~/.zenify/agent/runs/<run_id>/run.json`.

## Kết quả

Đường dẫn ngoài danh sách (đã giải symlink) thì thoát với mã 2 và in lý do ra stderr để Claude Code từ chối lệnh và báo cho model. Không có bản ghi của run, hoặc hook input không đọc được, cũng bị chặn.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--run` | run_id của job mà phiên đang làm (bắt buộc). |

## Ví dụ

```bash
echo '{"tool_name":"Write","cwd":"/w","tool_input":{"file_path":"/etc/hosts"}}' | zenify agent guard --run run-1
```
