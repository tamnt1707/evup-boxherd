# Thiết kế: app native Boxherd bằng Wails

Ngày: 2026-12-23. Trạng thái: chờ duyệt.

## Mục đích

Mở Boxherd trên Mac như một app (icon trong Dock, cửa sổ riêng), không cần gõ
lệnh hay dùng trình duyệt.

## Mục tiêu

- `Boxherd.app` chạy trên máy này, hiện đúng các màn hình web hiện có.
- Đóng cửa sổ thì app thoát. Job trên máy khách vẫn chạy tiếp.

## Chưa làm

Icon trên menu bar, thông báo, ký và notarize, tự cập nhật, đóng gói Linux, vẽ
lại giao diện.

## Các cách đã cân nhắc

| Cách | Đánh đổi |
|---|---|
| **Wails (đã chọn)** | Cùng ngôn ngữ Go, mở được cho Linux sau; cần thêm một bản build riêng |
| Vỏ Swift chứa WKWebView | Gọn, nhưng chỉ macOS và thêm một ngôn ngữ |
| Icon mở trình duyệt | Nhanh, nhưng không phải app native |

## Thiết kế

- **Module riêng `app/`** có `go.mod` của nó, trỏ về module chính. Nhờ vậy lệnh
  `boxherd`, `make check`, Docker và bản cross-compile không phải kéo theo Wails
  hay cgo.
- **Dùng lại server UI:** app gọi `web.Serve` trên `127.0.0.1` cổng ngẫu nhiên,
  không mở trình duyệt, rồi mở cửa sổ Wails v3 tới địa chỉ kèm token. Các kiểm
  tra `Host`, `Origin` và token giữ nguyên.
- **Một file chạy, hai vai:** mở không có tham số thì hiện cửa sổ; có tham số
  thì chạy như lệnh `boxherd`. Cần vậy vì khi ghép máy khách, Boxherd ghi lại
  đường dẫn của chính file đang chạy để chạy `agent`, `service` và `job-run`.
- **Đóng gói:** `make app` tạo `bin/Boxherd.app` (file chạy, `Info.plist`,
  icon); `make app-install` chép vào `~/Applications`. Không cần cài CLI
  `wails3`.
- **Icon:** một icon đơn giản theo logo ô vuông đang có trong giao diện.

## Kiểm chứng

- Test: có tham số thì đi vào CLI, không tham số thì đi vào cửa sổ.
- Mở app thật trên máy này: xem các màn hình, đổi ngôn ngữ và giao diện
  sáng/tối, copy lệnh mời, đóng cửa sổ và kiểm tra không còn tiến trình.
- `make check` vẫn pass và không đụng tới Wails.

## Lưu ý

- App dùng dữ liệu thật trong `~/.boxherd`, không phải dữ liệu demo.
- Nếu ghép máy này làm máy khách từ app, đừng di chuyển app sau đó.

## Để người làm quyết định

Phiên bản Wails v3 ổn định cụ thể, kích thước cửa sổ, cách vẽ icon.
