# Module và gate code mới

Repo khai báo module trong `.github/modules.json`. Mỗi file code (`.py`, `.ts`, `.go`, `.sh`...) phải thuộc đúng một module, và module đó phải cùng ngôn ngữ (`lang`) với file; CI chạy `zenify modules check` để chặn file code mới không có chủ.

Ngoại lệ: file web viết tay, không build (`.js .mjs .cjs .css .html .htm`, không có `package.json`) khai trong `staticAssets` của manifest, ví dụ `"staticAssets": ["app/static/**"]`. Chúng không thuộc module nào và không chạy lint, nhưng vẫn được `modules check` đếm: file `.js` ngoài cả module lẫn `staticAssets` vẫn lỗi. Đừng dựng module giả cho chúng; file vừa nằm trong `staticAssets` vừa khớp `include` của module bị báo `overlap`.

## Luồng làm việc

0. Repo chưa có `.github/modules.json`: tạo bằng `zenify module add <tên> --include <glob> --lang <ngôn ngữ> --profile <profile>` (lệnh tự tạo manifest); `modules check` thoát mã 2 cho tới khi file có.
1. Thêm file code mới. Chạy `zenify modules check`: file nào không thuộc module sẽ được liệt kê, kèm dòng `fix:`, thường là lệnh `zenify module add ...` chạy được ngay. Một file `.ts` hay `.go` mà `include` của module python vô tình nuốt vào bị báo `wrong-language` (gate của ngôn ngữ đó không chạy trên file ấy): thu hẹp `include` của module python rồi chạy lệnh `zenify module add ...` kèm theo. Hai trường hợp `fix:` là hướng dẫn bằng lời: ngôn ngữ chưa có profile (thêm profile vào zenify-kit trước), và thư mục có quá nhiều file xen kẽ với module khác để gợi ý một include gọn (tự chọn `--include` hẹp hơn).
2. Chạy lệnh trong `fix:`. Lệnh ghi module vào `.github/modules.json` (tạo file nếu repo chưa có).
3. Module `*-strict`: chạy `zenify modules render` để sinh config, rồi `git add`. Module `*-ratchet`: khai lệnh ngay lúc đăng ký bằng `--lint`, `--type`, `--test` (ít nhất một), vì CI chỉ chạy các lệnh khai ở đó.
4. Chạy lại `zenify modules check` đến khi sạch.

## Điều CI đọc

`zenify modules plan --base origin/main --json` in một dòng JSON: các module bị chạm và lệnh đã resolve. CI dựng matrix từ dòng này, không tự viết lệnh. Định dạng đầy đủ: [zenify modules plan](/reference/cli/zenify_modules_plan).

## Quy tắc ngắn

- Config sinh từ profile (strict) không sửa tay: sửa manifest rồi `zenify modules render`.
- Ngoại lệ của module strict có hạn, tối đa 12 tháng; quá hạn là lỗi.
- Ngôn ngữ chưa có profile thì chưa đăng ký được: thêm profile bằng một PR vào zenify-kit.

Chi tiết từng lệnh: [zenify modules check](/reference/cli/zenify_modules_check), [zenify modules render](/reference/cli/zenify_modules_render), [zenify module add](/reference/cli/zenify_module_add).
