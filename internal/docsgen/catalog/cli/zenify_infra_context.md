---
summary: In hoặc đặt context của `infra env`, `infra ui` và `infra logs`, là `local` (devbox) hoặc `staging`.
---
## Khi nào dùng

Khi bạn sắp làm nhiều lệnh trên staging và không muốn gõ `--stg` mỗi lần, hoặc khi muốn kiểm tra mình đang ở context nào.

## Kết quả

Không đối số, lệnh in `local` hoặc `staging`. Có đối số, lệnh lưu vào `<zenify home>/infra-context` (quyền 0600, mặc định home là `~/.zenify`) và in `context: <giá trị>`. Chưa lưu gì thì context là `local`. Giá trị khác `local`/`staging` thoát mã 2.

Context chỉ áp cho `env ls|set|unset`, `ui` và `logs`. Các lệnh `infra` khác (`up`, `deploy`, `target`, `status`, `rm`...) không đọc context và vẫn chỉ làm việc với devbox. Cờ `--local` hoặc `--stg` trên từng lệnh thắng context đã lưu; đặt cả hai cờ thì thoát mã 2. Ở staging, `env`, `ui` và `logs` in `context: staging` ra stderr trước khi chạy.

## Ví dụ

```bash
zenify infra context staging
zenify infra context
zenify infra context local
```
