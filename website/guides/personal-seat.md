---
title: Seat cá nhân (zenify agent)
---

# Seat cá nhân (zenify agent)

Seat cá nhân cho phép zenie giao bug của chính bạn về máy bạn, thay vì chạy trên máy chủ của zenie. Khi máy bạn đang online, zenie chuyển job fix cho daemon `zenify agent serve`; daemon mở một phiên Claude Code trong worktree riêng. Bạn xem và nhắn thêm vào phiên đó từ app Claude (Remote Control). Kết quả quay về như luồng thường: thẻ Telegram của zenie và một PR để bạn merge.

Máy offline, daemon chết hoặc không nhận job thì zenie tự chuyển job về luồng thường, bạn không phải làm gì.

## Yêu cầu

- Zenie phải bật `ZENIE_PERSONAL_SEATS=1`. Mặc định tắt; khi tắt, seat đã đăng ký không nhận job nào.
- Login GitHub của bạn đã gắn với một người đang hoạt động trong zenie (nhắn zenie trên Telegram nếu chưa).
- Trên PATH có `tmux`, `claude` (đã đăng nhập) và `gh`. Thiếu thứ gì thì daemon không nhận job mới, ghi lý do vào state và thử lại sau 60 giây (job đang chạy vẫn được giám sát và gia hạn lease); xem bằng `zenify agent status`.
- Mỗi login có tối đa 3 máy; lần đăng ký thứ 4 bị từ chối với `seat_limit`.

## Lệnh

| Lệnh | Mục đích |
|---|---|
| `zenify agent register` | Đăng ký máy này làm seat (một lần mỗi máy, `--name` đặt tên máy). |
| `zenify agent serve` | Chạy daemon: long-poll zenie, nhận job, mở phiên, báo kết quả. Thường do service chạy; chạy tay để xem log. |
| `zenify agent install` | Cài daemon thành service của user (systemd trên Linux, launchd trên macOS) và chạy ngay; ghi `PATH` hiện tại và `--manifest`/`--overlay` (nếu có) vào service. |
| `zenify agent stop` | Dừng và gỡ service; phiên tmux đang chạy được giữ nguyên. |
| `zenify agent status` | In seat, trạng thái poll, sandbox, job đang chạy và lệnh `tmux attach`. Không gọi mạng, không in secret. |
| `zenify agent pause` | Zenie không giao job mới về máy nữa, vẫn giữ đăng ký. |
| `zenify agent resume` | Nhận job trở lại sau `pause`. |
| `zenify agent unregister` | Xóa seat phía zenie và xóa credential local. Job đang chờ của seat quay về luồng thường. |

Thứ tự thường dùng: `register`, rồi `install`, rồi `status` để kiểm tra. Chi tiết cờ ở [`zenify agent`](/reference/cli/zenify_agent).

## Một job chạy thế nào

```mermaid
flowchart TD
  A["Zenie có bug của bạn và máy bạn online"] --> B["Daemon nhận job, giữ quyền bằng lease"]
  B --> C["Tạo worktree riêng từ ref của job"]
  C --> D["Mở tmux zenie-run_id chạy claude --remote-control"]
  D --> E["Phiên fix, commit, push branch, mở PR"]
  E --> F["Báo kết quả: thẻ Telegram và PR"]
  A -. "máy offline hoặc daemon chết" .-> G["Zenie chuyển về luồng thường"]
  class A,B,C,D,E,F,G action
```

*Luồng một job trên seat cá nhân*

- Phiên bắt đầu ở gốc workspace (để có plugin `znf`, MCP zenie và CLAUDE.md của workspace) nhưng chỉ làm việc trong worktree của job. Prompt nêu rõ đường dẫn worktree và branch.
- Câu hỏi của phiên đi qua `zenify await` thành thẻ Telegram cho bạn; câu trả lời được đưa lại vào đúng phiên đó.
- Bạn mở phiên trên app Claude (hoặc `tmux attach -t zenie-<run_id>`) để xem hoặc nhắn thêm bất cứ lúc nào. Run vẫn tính là của daemon và vẫn báo kết quả.
- Daemon gia hạn lease 10 phút bằng heartbeat khi phiên đang chạy. Lease hết (máy tắt, daemon bị kill) thì zenie chuyển job về luồng thường. Daemon bận thì không nhận job mới; job chờ quá lâu được trả lại cho zenie.

## File nằm ở đâu

- `~/.zenify/agent/machine.json` (quyền `0600`): id và secret của seat. Không in ra màn hình hay log; đừng chia sẻ.
- `~/.zenify/agent/state.json`: state daemon ghi để `status` đọc.
- `~/.zenify/agent/runs/<run_id>/`: `run.json` và thư mục out của từng run (summary, report).
- `<workspace>/worktrees/<repo>-zen-<n>-<run>`: worktree của job.
- tmux session `zenie-<run_id>`: vào bằng `tmux attach -t zenie-<run_id>` (lệnh chính xác có trong `zenify agent status`).

## Phiên không được làm gì

Phiên chạy không có ai bấm duyệt (`bypassPermissions`), nên giới hạn nằm ở deny list và hook, có hiệu lực cả khi bypass:

- Push lên `staging`, `main`, `develop`, `release*` (kể cả `HEAD:main`, `--force`).
- `gh pr merge`. Phiên chỉ mở PR; merge là quyết định của bạn.
- `ssh`, `scp`.
- `zenify data run ... --write`. Việc cần duyệt đi qua `zenify await`.
- Ghi file ngoài worktree, thư mục `.git` chung của repo, thư mục out của run và `~/.zenify/await`; sửa hook hoặc config của `.git`.
- Đụng vào checkout chính: lệnh git làm thay đổi (switch, checkout, stash, reset, commit, merge, rebase...) ngoài worktree bị chặn.

## Sandbox trên Linux

Trên macOS, và trên Linux dựng được sandbox, phiên chạy trong sandbox của Claude Code (chỉ ghi được vào các thư mục ở trên). Linux chỉ bật sandbox khi có `bwrap` và `socat` và hệ thống cho phép user namespace. Ubuntu 24+ mặc định chặn user namespace (`kernel.apparmor_restrict_unprivileged_userns=1`). Khi không dựng được, phiên chạy không sandbox và `zenify agent status` ghi `sandbox: off` kèm lý do. Lúc đó bạn vẫn được bảo vệ bởi deny list và hook `zenify agent guard` chặn ghi ngoài phạm vi, nhưng không có lớp cô lập ở mức hệ điều hành, nên chỉ đăng ký máy mà bạn chấp nhận mức đó.

## Giới hạn của hook guard

Hook guard với lệnh Bash là lưới chặn sai sót và lệnh tiêm ngây thơ, không phải ranh giới bảo mật.

- Nó đọc câu lệnh trước khi chạy và chặn những dạng nó nhận ra: `eval`, `bash -c` có biến, đích `git push` chứa biến hay glob, `git -c`/`GIT_DIR` với lệnh ghi, `gh api` tới `/merge` hay `/git/refs`, ghi vào hooks/config của git. Thông báo bảo phiên chạy lệnh dạng đơn giản từ trong worktree; `git push` luôn phải ghi rõ `origin <nhánh của job>`.
- Một lệnh cố tình viết vòng vẫn lọt được: tên lệnh nằm trong biến (`G=git; $G ...`), `xargs git`, `cd` trong pipeline làm guard đoán sai thư mục, lệnh git cấp thấp (`read-tree`, `update-index`) trỏ vào checkout chính, `gh alias` hay `gh api graphql` để merge, script không có shebang.
- Push lên `staging`/`main` vẫn an toàn dù guard bị lách: ruleset GitHub của các repo bắt buộc PR và không cho ai bypass.
- Sửa checkout chính: sandbox (macOS, Linux có user namespace) chặn chắc chắn vì checkout chính nằm ngoài vùng được ghi; Linux không sandbox thì chỉ có guard.
- Merge một PR đã xanh qua đường guard không nhận ra: không lớp nào trên máy chặn chắc chắn, vì phiên cần mạng tới GitHub để push. Lớp chặn là ruleset của repo (check `Zenie Review`, CI bắt buộc).

## Xem thêm

[`zenify agent`](/reference/cli/zenify_agent), [Chế độ không người](/guides/autonomous), [Dùng credential broker](/guides/broker-client), [Quan sát và an toàn](/guides/observe-and-safety).

<!-- Nguồn (cho người bảo trì, không hiển thị):
- `internal/cli/agent.go` (các lệnh register/serve/install/stop/status/pause/resume/unregister/guard)
- `internal/agentseat/settings.go` (denyRules, sandbox, hook guard), `guard.go`, `bashguard.go`
- `internal/agentseat/serve.go` (lease, heartbeat, tmux zenie-<run_id>, state.json)
- spec docs/specs/_cross/2026-12-11-personal-seat-bug-dispatch-design.md (FR-1, FR-3, FR-4, FR-6, FR-9)
-->
