---
summary: Quyết định agent verify trên env local của devbox hay trên dev server ở host, theo feature `infra`, `state.json` và sức khoẻ platform.
---
## Khi nào dùng

`znf:run` gọi lệnh này đầu tiên và chỉ rẽ nhánh theo output: `host` → dựng dev server trên host như cũ; `infra` → `zenify infra deploy --local --json`; exit khác 0 → dừng, báo lỗi, không dựng dev server thay thế. Lệnh chỉ đọc, không deploy và không cần `--local`.

## Kết quả

Lệnh kiểm theo thứ tự và dừng ở điều kiện đầu tiên khớp:

1. `ZNF_AUTONOMOUS=1` → `{"use":"host","reason":"autonomous"}`, exit 0.
2. Feature `infra` off (hoặc không có workspace) → `{"use":"host","reason":"feature off"}`, exit 0.
3. Không có `~/.zenify/infra/state.json` (máy chưa `infra up`, ví dụ laptop) → `{"use":"host","reason":"no local infra on this machine"}`, exit 0.
4. Có state nhưng platform không khoẻ theo `zenify infra status`: k3s hoặc ArgoCD `not installed`, `local-platform` không `Synced/Healthy`, DNS không resolve, hoặc đọc trạng thái lỗi (kể cả quá 20 giây không có trả lời) → exit 1, không in object nào, stderr `local infra unhealthy: <thành phần>=<giá trị>, …; run /znf:doctor --infra`. Không bao giờ tự chuyển sang `host`. Registry và Traefik không được kiểm ở đây; lỗi riêng của chúng lộ ra ở bước deploy.
5. Còn lại → `{"use":"infra","domain":"<domain trong state.json>","slug":"<slug worktree hiện tại>"}`, exit 0; ngoài worktree thì không có `slug`.

Lỗi đọc `.zenify-overlay.yaml`, `state.json` hay `infra.json` làm lệnh thoát mã 1 kèm lỗi, không bị coi là feature off. Không có `--json` thì lệnh in một dòng: `host (<reason>)` hoặc `infra <domain> <slug>`.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--json` | In một object JSON thay cho dòng chữ. |

## Ví dụ

```bash
zenify infra target --json
```
