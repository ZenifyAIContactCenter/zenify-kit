---
summary: Lấy trước node Figma vào cache trên máy để các lần đọc design sau không phải gọi lại server Figma.
---
## Khi nào dùng

Khi bạn muốn cache sẵn một hay nhiều link Figma trước khi làm feature, lấy thêm phần sâu (`variables`, `design-context`) bằng `--deep`, hoặc làm mới design đã cache bằng `--refresh`.

## Cách hoạt động

1. Skill chạy `zenify figma status --json` cho các link và xác định phần còn thiếu của từng node: phần nhẹ (`metadata`, `screenshot`) còn thiếu, thêm phần sâu khi có `--deep`. Với `--refresh`, skill lấy lại cả hai phần nhẹ cùng mọi phần sâu node đã có trong cache (để không còn phần cũ), và mọi phần sâu khi có thêm `--deep`.
2. Không node nào thiếu gì: skill báo "cache complete" và không gọi tool `zenify-figma` nào, kể cả `create_session`.
3. Có phần cần lấy: skill gọi `create_session` một lần mỗi file, rồi chỉ gọi đúng các tool cho phần thiếu (`get_metadata`, `get_screenshot`, `get_variable_defs`, `get_design_context`), lưu kết quả vào scratchpad. Guide `figma-design-to-code` chỉ đọc một lần mỗi lần chạy, trước lần gọi `get_design_context` đầu tiên.
4. Sau mỗi phần, skill chạy `zenify figma record <link> --part <part> --from <file>` để đưa vào cache. File `--from` phải nằm trong `$TMPDIR` hoặc `/tmp`; scratchpad ở chỗ khác thì skill lưu part ra file tạm trong `$TMPDIR` trước.
5. Cuối cùng skill in bảng `zenify figma status` và liệt kê phần đã lấy, phần đọc từ cache, phần lỗi.

## Lưu ý

Chỉ link `figma.com/design` có `node-id` thường (`<n>-<n>`) mới được cache; node instance/text (`node-id` bắt đầu bằng `I`, `T` hoặc chứa `;`) vẫn đọc từ server như trước. URL asset trong `design-context` bị xoá khi ghi cache. Xoá `~/.zenify/cache/figma` lúc nào cũng an toàn. Node lớn (section/page) chỉ lưu các con cấp 1 của metadata. Thiếu server, chưa đăng nhập, không có quyền hay hết lượt gọi được xử lý như mục "When the server is missing" của `figma-design.md`. URL screenshot là bí mật ngắn hạn, không bao giờ được chép ra ngoài lệnh `curl`; lệnh `curl` tải screenshot sẽ hỏi quyền.
