---
summary: Nhóm lệnh quản lý cache dữ liệu node Figma trên đĩa, để agent không phải gọi lại Figma MCP cho node đã lấy.
---
## Tổng quan

Gồm `status` (báo node đã có gì trong cache) và `record` (ghi lại một part agent vừa lấy qua Figma MCP). Lệnh không gọi mạng và không gọi MCP: agent tự lấy dữ liệu, lệnh chỉ lưu và báo cáo. Cache nằm ở `~/.zenify/cache/figma` (đổi bằng env `ZENIFY_FIGMA_CACHE`), mỗi node một thư mục `<fileKey>/<nodeId>`. Chỉ link `figma.com/design` có `node-id` được cache.
