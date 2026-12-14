---
summary: Quy ước viết app React Native — token màu/chữ thay mã hex, khoảng cách / chiều cao control / vùng chạm, đổi JS hay đổi native, OTA trên binary cũ, module native iOS/Android đối xứng, quyền, push nền, log bản release.
---
## Khi nào dùng

Khi viết hoặc sửa code trong một app React Native (repo có dependency `react-native` và thư mục `ios/`, `android/`). Bảng định tuyến `_shared/skill-routing` tự gợi ý skill này cho task chạm vào app; gọi tay bằng `/znf:react-native-patterns`. Skill `<repo>-conventions` của app (nếu có) ghi tên cụ thể của module theme, bộ UI và module native — đọc cả hai, chỗ khác nhau thì theo skill của repo.

## Cách hoạt động

1. Skill yêu cầu màu và kiểu chữ lấy từ một module theme, đặt tên token theo vai trò (`text.secondary`, `bg.subtle`) thay vì theo màu, để sau này thêm dark mode chỉ là thêm một bảng giá trị chứ không phải sửa từng màn. Thang chữ lấy từ một chuẩn của nền tảng (Apple HIG hoặc Material 3), giữ nguyên tên vai trò của chuẩn đó và chép cỡ, chiều cao dòng, độ đậm từ bảng gốc — không tự đặt tên kiểu `sm`/`lg` vì dễ bị hiểu nhầm thành cỡ Tailwind.
2. Skill hướng dẫn chuyển app cũ sang token mà không đổi giao diện: chỉ thay mã hex khớp chính xác một token, giữ hằng số cũ (đánh dấu deprecated) thay vì sửa giá trị, và coi mọi thay đổi giá trị là thay đổi thiết kế cần ảnh trước/sau. Chặn tái phát bằng luật lint và một script đếm mà PR chỉ được làm giảm.
3. Skill quy định khoảng cách, chiều cao nút / ô nhập / ô tìm kiếm và vùng chạm lấy từ token theo control hệ thống (iOS: nút 28 / 34 / 50, ô nhập 44, ô tìm kiếm 36; vùng chạm tối thiểu 44pt, Android 48dp). Control nhỏ hơn vùng chạm thì bù `hitSlop`; ô nhập thì cả khung là `Pressable` focus vào `TextInput`. Chữ gõ trong ô nhập dùng cỡ body, không đặt `lineHeight` cho ô một dòng vì iOS lệch chữ. Chi tiết trong `references/sizing.md`.
4. Skill quy định icon: app đã cài `lucide-react-native` thì icon mới lấy từ thư viện này, chọn đúng tên icon mà màn web tương ứng dùng trong `lucide-react` để hai bên giống nhau; màu lấy từ token theme (không mã hex), cỡ và nét lấy từ hằng số có tên. Không thay hàng loạt icon của bộ cũ trong PR tính năng vì đổi icon là đổi giao diện (cần ảnh trước/sau); thêm `lucide-react-native` / `react-native-svg` vào app chưa có là thay đổi native. Chi tiết trong `references/icons.md`.
5. Skill phân biệt thay đổi chỉ JS (Metro tải lại, ship được qua OTA) với thay đổi native (module native, `Info.plist`, `AndroidManifest.xml`, thư viện có code native) — loại sau phải build lại cả hai nền tảng, không ship qua OTA được. Với thay đổi JS, build thử bundle để bắt lỗi import và alias mà type check không thấy. Bản OTA cũng tới máy còn binary cũ, nên JS gọi hàm native mới phải kiểm hàm có tồn tại không và có đường lùi. Màn native hiện trước khi JS chạy (notification, màn cuộc gọi) không tự cập nhật khi JS nạp cấu hình sau — JS phải chủ động báo làm mới.
6. Skill nhắc một API native phải có ở cả iOS lẫn Android với cùng tên trường sự kiện, và callback có thể về trên luồng nền phải chuyển sang luồng chính trước khi chạm UI.
7. Skill mô tả luồng xin quyền: hỏi đúng lúc cần, `check` → `request` → mở Cài đặt nếu bị chặn; hộp thoại hệ thống chỉ hiện khi app ở foreground nên việc phát sinh lúc ở nền phải đợi app mở lại mới hỏi.

## Lưu ý

Push VoIP và âm thanh cuộc gọi không chạy trên iOS simulator — luồng push / cuộc gọi phải test trên máy thật. Bản release thường bỏ `console.*`, nên log chẩn đoán production phải đi qua logger gửi về server. Khi nâng Xcode / iOS SDK, kiểm bản archive còn chạy trên iOS thấp nhất app hỗ trợ: toolchain mới có thể liên kết symbol mà iOS cũ không có, app crash ngay lúc mở trước khi JS chạy. Phần tối ưu hiệu năng sâu (Hermes, bundle, re-render) để cho skill hiệu năng React Native chuyên dụng nếu máy có cài.
