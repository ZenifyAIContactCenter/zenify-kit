---
summary: Ghi quan hệ blocked by giữa các work item Plane.
---
## Khi nào dùng

Khi một việc phải chờ việc khác xong mới làm được. Tool `workitem_relation` của MCP Plane trả 404 trên bản Plane team đang chạy, nên dùng lệnh này. Lệnh đọc quan hệ đang có, bỏ qua quan hệ đã ghi và chỉ thêm quan hệ còn thiếu, nên chạy lại không tạo trùng.

API của Plane không có lệnh gỡ quan hệ: ghi nhầm thì gỡ trên giao diện Plane.

## Kết quả

In `plane: <KEY> blocked by <KEY>, ...: added` hoặc `already set`. Mã không tồn tại, hoặc hai việc chặn lẫn nhau, thì lệnh thoát mã 1 và không ghi gì. Sai cú pháp, thiếu PAT hoặc manifest không khai báo Plane thì thoát mã 2.

## Ví dụ

```bash
zenify plane relate ZEN-12 --blocked-by ZEN-10
zenify plane relate ZEN-12 --blocked-by ZEN-10,ZEN-11
```
