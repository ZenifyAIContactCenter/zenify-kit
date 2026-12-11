---
summary: Nhóm lệnh đăng ký máy dev làm seat cá nhân để zenie giao job bug về máy này.
---
## Khi nào dùng

Khi bạn là owner của lỗi PostHog và muốn zenie giao job sửa lỗi về máy của chính bạn, chạy trong phiên Claude có Remote Control. Các lệnh con: `register`, `unregister`, `pause`, `resume`, `status`, `serve`, `install`, `stop`; `report` và `guard` là hook của phiên job. Máy nhận job qua long-poll tới zenie bằng credential broker. `machine_id` và `machine_secret` lưu ở `~/.zenify/agent/machine.json` (quyền 0600, không bao giờ được in).

## Kết quả

Chưa đăng ký seat thì mọi thứ giữ nguyên như trước; zenie không giao gì về máy.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--manifest` | File manifest có `broker:` quyết định broker. Mặc định là manifest nhúng sẵn trong binary, không bao giờ là file trong thư mục hiện tại. |
| `--overlay` | File overlay cá nhân. Mặc định không có; overlay không đổi `broker:`. |

## Ví dụ

```bash
zenify agent status
```
