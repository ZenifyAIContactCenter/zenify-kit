---
summary: Đăng ký một module có sẵn vào `.github/modules.json`, tạo manifest nếu repo chưa có.
---
## Khi nào dùng

Khi `zenify modules check` báo file code không thuộc module nào: lệnh `zenify module add ...` kèm đúng tham số được in sẵn trong dòng `fix:`.

## Kết quả

Lệnh thêm module vào cuối danh sách và ghi lại manifest theo định dạng chuẩn (thụt hai dấu cách, có xuống dòng cuối). Tên phải là chữ thường, số, `_` hoặc `-`. Lệnh từ chối và thoát mã 2 khi tên đã có, khi thiếu `--include`, `--lang` hay `--profile`, khi profile không có trong kit hoặc thuộc ngôn ngữ khác `--lang`, khi `--lockfile` là file code hoặc đường dẫn không sạch, khi `--runtime` không phải một phiên bản (chữ, số, `. _ + -`, tối đa 32 ký tự). Module `*-ratchet` cần thêm khóa `commands` sửa tay trong manifest: `module add` chưa có cờ cho việc đó. Lệnh chỉ kiểm tham số, không kiểm file: chạy `zenify modules check` sau đó để biết module đã đủ điều kiện chưa (lockfile, AGENTS.md).

## Ví dụ

```bash
zenify module add frontend --include 'frontend/**' --lang typescript --profile typescript-strict --lockfile frontend/package-lock.json
zenify module add svc --include 'svc/**' --include 'tests/svc/**' --lang python --profile python-ratchet --lockfile requirements.txt --runtime 3.12
```
