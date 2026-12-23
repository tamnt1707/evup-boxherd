# Thiết kế: giao diện mới cho Boxherd

Ngày: 2026-12-23. Trạng thái: chờ duyệt.
Mockup: [2026-12-23-ui-redesign-mockup.html](2026-12-23-ui-redesign-mockup.html) (dữ liệu giả).

## Mục đích

Giao diện hiện tại chưa đẹp: trông như trang web, thẻ máy nhiều chữ, ô số liệu
chiếm chỗ. Cần giống một app Mac và theo design system EvUp.

## Các cách đã cân nhắc

| Cách | Đánh đổi |
|---|---|
| Thanh bên, danh sách, chi tiết | Giống app Mac; phải viết lại bố cục các màn |
| Giữ bố cục, chỉnh lại | Nhanh, vẫn mang dáng trang web |

Đã chọn: thanh bên, danh sách, chi tiết, kèm màu và font của design system EvUp.

## Thiết kế

- **Khung:** thanh bên (Machines, Jobs, Settings, vai của máy này).
- **Machines:** danh sách gọn (biểu tượng trạng thái, tên, một số liệu, một dòng
  phụ) và khung chi tiết bên phải. Bỏ sáu ô số liệu, thay bằng một dòng tóm tắt.
- **Jobs:** cùng kiểu: danh sách job bên trái, hội thoại bên phải.
- **Settings, chọn vai, Connect:** một cột.
- **Keep awake:** chỉ nằm ở khung chi tiết, dạng ba nút liền nhau.
- **Cửa sổ hẹp:** thanh bên lên trên; danh sách và chi tiết thành hai màn, có
  nút quay lại.
- **Màu:** token neutral và `--signal` của `evup-boilerplate`
  (`src/styles/theme.css`), sáng, tối và theo hệ thống. Không shadow.
- **Font:** Geist (có bộ chữ tiếng Việt), thay Be Vietnam Pro.
- **Logo:** giữ logo bốn ô vuông riêng của Boxherd, không dùng logo EvUp (chủ
  dự án đổi ý sau khi xem bản đầu).

## Giữ nguyên

Mọi chức năng và API hiện có, kể cả những thứ mockup không vẽ: đổi tên, gỡ máy,
mô tả và tag, job gần đây, công cụ được phép của project, chọn cách đăng nhập,
cảnh báo keep-awake, độ trễ, load và uptime. Hai ngôn ngữ, CSP và token phiên
không đổi.

## Chưa làm

Đổi sang React hay shadcn, tính năng mới, icon menu bar.

## Kiểm chứng

- `make check` (gồm test giữ token sáng và tối) và `make e2e` pass.
- Xem từng màn ở demo: hai theme, hai ngôn ngữ, cửa sổ rộng và 320px, và trong
  `Boxherd.app`.
