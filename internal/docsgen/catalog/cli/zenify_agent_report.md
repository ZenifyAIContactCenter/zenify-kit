---
summary: Hook Stop của phiên seat cá nhân: ghi $ZNF_OUT/report.json theo hợp đồng result.json của zenie.
---
## Khi nào dùng

Không chạy tay: `zenify agent serve` cài lệnh này làm hook `Stop` trong `--settings` của phiên Claude trên máy dev. Mỗi lượt phiên kết thúc, hook đọc JSON của Claude Code từ stdin (`session_id`, `transcript_path`, `cwd`), thư mục `ZNF_OUT`, các record của `zenify await` trong `~/.zenify/await/` và `gh pr view` trong worktree, rồi ghi `$ZNF_OUT/report.json`.

## Kết quả

File `report.json` ghi nguyên tử (file tạm rồi đổi tên), quyền 0600, luôn có `run_id` và `session_id`. Trường `outcome` là một trong: `await` (có record await mới, chưa nằm trong `await-before.txt`), `pr` (PR của nhánh có head đúng bằng HEAD của worktree; kèm `summary {cause, fix}` mỗi trường tối đa 1000 ký tự nếu có `summary.json`), `moved` (PR có head khác HEAD), `no_change` (có `no-change.json`), `seat_limit` (transcript báo hết quota), `none` (lượt trò chuyện không có kết quả: daemon không gửi gì). Chuỗi dạng `ghp_…`, `github_pat_…`, `sk-…` và JWT bị thay bằng `[redacted]`. Hook không bao giờ thoát mã 2 để không chặn phiên dừng.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--run` | `run_id` của job mà phiên này đang làm. Bắt buộc. |
| `--manifest` | Không dùng bởi lệnh này (cờ chung của nhóm `agent`). |
| `--overlay` | Không dùng bởi lệnh này (cờ chung của nhóm `agent`). |

## Ví dụ

```bash
echo '{"session_id":"s","transcript_path":"/path/t.jsonl","cwd":"/path/worktree"}' | ZNF_OUT=/tmp/out zenify agent report --run r_123
```
