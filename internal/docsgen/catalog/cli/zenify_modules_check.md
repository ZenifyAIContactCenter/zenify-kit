---
summary: Kiểm tra mọi file code của repo thuộc đúng một module, và mỗi module đủ điều kiện: profile, lockfile, AGENTS.md, ngoại lệ còn hạn, config sinh ra không bị sửa tay.
---
## Khi nào dùng

Trước khi push khi bạn thêm file code mới hoặc sửa `.github/modules.json`, và trong CI của mọi repo có manifest. Lệnh đọc danh sách file từ git. File đã track chịu mọi luật; file chưa track (không bị ignore) chỉ bị kiểm khi là file code, để bắt file mới trước khi `git add`. Lockfile, AGENTS.md và config sinh ra chỉ tính khi đã `git add`, vì CI chỉ thấy file đã track.

## Các luật

- **Đúng một module:** file code (nhận theo đuôi: `.py`, `.ts` `.tsx` `.js` `.jsx` `.mjs` `.cjs`, `.go`, `.sh` `.bash`, `.rs`, `.kt` `.kts`, `.swift`, `.java`) phải khớp `include` của đúng một module. Không khớp module nào, hoặc khớp hai, đều lỗi.
- **Đuôi lạ:** file không khớp `nonCode`, không phải asset có sẵn và không có đuôi code cũng lỗi. Cách sửa: thêm glob vào `nonCode` (đuôi phân biệt hoa thường), hoặc thêm đuôi vào bảng ngôn ngữ của kit. Web file viết tay không build thì khai vào `staticAssets` thay vì dựng module giả. `nonCode` chỉ miễn cho file không phải code: nó không bao giờ tắt luật "đúng một module" của file `.py`, `.ts`...
- **Profile:** profile phải có trong kit và khớp `lang`. Ngôn ngữ chưa có profile thì không đăng ký được; thêm profile bằng một PR vào zenify-kit.
- **Lệnh và ngoại lệ:** `*-ratchet` phải khai ít nhất một lệnh trong `commands` (khóa `lint`, `type`, `test`), nếu không CI không chạy gì; `*-strict` không được có `commands`. `exceptions` chỉ cho `*-strict`; thiếu `rule`, `reason` hay `expires`, đã quá hạn, hoặc hạn quá 12 tháng, đều lỗi.
- **Lockfile:** module phải khai `lockfile` và file đó phải có trong repo. Module `shell` không cần lockfile.
- **AGENTS.md hoặc CLAUDE.md:** có ở thư mục của module hoặc thư mục cha gần nhất, tối đa 8 KiB. Module `*-strict` phải có file riêng ngay trong thư mục của nó.
- **Chống sửa tay:** config sinh từ profile được render lại và so từng byte với file trong repo. Khác hoặc thiếu thì lỗi; sửa `.github/modules.json` rồi chạy `zenify modules render`.

## Kết quả

Vi phạm cùng loại và cùng cách sửa được gộp thành một khối: một dòng mô tả, danh sách file (tối đa 20, phần còn lại ghi số lượng) và một dòng `fix:` với lệnh chạy được. Mọi lệnh trong `fix:` mang `--repo` khi bạn chạy với `--repo`. Thoát mã 0 khi sạch, 1 khi có vi phạm, 2 khi đầu vào sai (không phải repo git, thiếu hoặc hỏng manifest). Câu báo vi phạm viết tiếng Anh có chủ đích để dán thẳng vào CI log.

## Ví dụ

```bash
zenify modules check
zenify modules check --repo ../other-repo
```
