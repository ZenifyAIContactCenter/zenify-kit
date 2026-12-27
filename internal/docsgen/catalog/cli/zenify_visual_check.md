---
summary: So ảnh chụp từng route với baseline, hoặc chụp lại baseline khi giao diện đổi có chủ ý.
---
## Khi nào dùng

Khi diff đổi giao diện và repo có `.znf/visual/routes.json`. Bước verify của `/znf:ship` chạy lệnh này trước khi dispatch agent `ui-verifier`. Golden diff bắt lệch ở vùng không liên quan tới thay đổi, còn `ui-verifier` đo phần tử vừa đổi.

## Kết quả

Lệnh đăng nhập một lần bằng tài khoản E2E lấy từ broker khi manifest khai báo `broker:`, hoặc bằng các key `E2E_DOMAIN`, `E2E_EMAIL`, `E2E_PASSWORD` trong `.zenify/.env` khi không có broker, mở từng route trong `routes.json`, chờ font tải xong, che các vùng khai trong `mask`, rồi so ảnh toàn trang với baseline trong `.znf/visual/__snapshots__`. Lệch thì lệnh báo "visual mismatch" và trỏ tới ảnh diff trong `.znf/visual/__diff__`.

Mỗi route khai `name`, `path`, tùy chọn `waitFor` là selector cần chờ và `mask` là danh sách selector vùng động như badge thông báo hay đồng hồ.

App hiện hộp thoại ngay sau khi đăng nhập (nhắc bật xác thực 2 lớp, tour hướng dẫn) thì hộp thoại che mọi route. Repo khai selector của nút đóng nó trong file tùy chọn `.znf/visual/visual.config.json`, dạng `{ "dismissAfterLogin": ["<selector>"] }`. Sau khi đăng nhập, mỗi selector hiện ra trong 5 giây được bấm và phải biến mất; selector không hiện thì bỏ qua. Bước này chạy trước khi lưu storage state, nên trạng thái "đã đóng" app ghi vào localStorage hay cookie áp cho mọi route. Không có file hay không có trường thì không bấm gì; trường sai kiểu làm bước đăng nhập lỗi.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--port` | Port dev server trên máy bạn. Phải có đúng một trong `--port` hoặc `--base-url`. |
| `--base-url` | URL app trên env local, dạng `https://*.<domain>` với `<domain>` ghi trong `~/.zenify/infra/state.json`. Container dùng DNS của env và bỏ qua lỗi chứng chỉ riêng của env. URL loopback hay domain khác bị từ chối với mã 2; dev server trên host dùng `--port`. |
| `--repo` | Đường dẫn repo. Mặc định thư mục hiện tại. |
| `--role` | Role tài khoản E2E xin từ broker (`administrator`, `supervisor`, `team_leader`, `agent`, `sale`, `sale_team_leader`). Cần manifest khai báo `broker:` hoặc `ZNF_E2E_ACCOUNTS_FILE`; không có cả hai thì lệnh thoát mã 2. Thông tin đăng nhập chỉ đi vào tiến trình `docker`. Khi `ZNF_E2E_ACCOUNTS_FILE` khác rỗng, tài khoản của role đọc từ file JSON đó, không gọi broker. |
| `--update` | Chụp lại baseline thay cho so. Dùng khi giao diện đổi có chủ ý, rồi commit ảnh mới. |

## Ví dụ

```bash
zenify visual check --repo repos/contact-center-web --port 3312
zenify visual check --repo repos/contact-center-web --port 3312 --update
zenify visual check --repo repos/contact-center-web --base-url https://web-x.zenify.test
```

## Lưu ý

Cần Docker đang chạy. Thiếu Docker hoặc daemon chưa bật, lệnh báo rõ thay cho báo lệch ảnh.
