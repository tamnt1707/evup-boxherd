# Thiết kế: bộ cài .dmg và nút lấy token

Ngày: 2026-12-23. Trạng thái: chờ duyệt. Làm sau khi xong giao diện mới.

## Mục đích

Bớt việc phải gõ lệnh: cài app bằng kéo thả, lấy token ngay từ Settings.

## Bộ cài .dmg

- `make dmg` tạo `dist/Boxherd-<version>-<arch>.dmg` bằng `hdiutil` có sẵn, gồm
  `Boxherd.app` và lối tắt tới `/Applications`.
- Bản đầu build cho kiến trúc của máy đang build.
- Máy này chưa có chứng chỉ Developer ID, nên app chỉ ký ad-hoc. Máy Mac khác
  tải về sẽ bị Gatekeeper chặn lần đầu, phải vào System Settings → Privacy &
  Security → Open Anyway. Muốn hết cảnh báo cần tài khoản Apple Developer.
- README ghi cách cài và bước Open Anyway.

## Nút lấy token

`claude setup-token` mở trình duyệt để đăng nhập, rồi in token ra terminal và
không lưu.

| Cách | Đánh đổi |
|---|---|
| **A. Mở Terminal chạy sẵn lệnh (đề xuất)** | Bạn vẫn copy và dán token; không phụ thuộc cách Claude in ra, Boxherd không đụng thêm vào token |
| B. Boxherd tự chạy lệnh và đọc token | Một nút là xong; dễ hỏng khi Claude đổi cách in, phải đọc output chứa bí mật, thêm thư viện terminal giả |

Theo cách A: trong Settings có nút **Get a token**. Server của UI mở Terminal
(macOS) chạy `claude setup-token`; ô dán token nằm ngay dưới. Lệnh mở là cố
định, không nhận chuỗi từ trang web. Không mở được (không thấy `claude`, hoặc
Linux không có terminal) thì hiện lệnh kèm nút copy.

## Chưa làm

Ký và notarize, tự cập nhật, gói cài cho Linux, build universal.

## Kiểm chứng

- Mount file `.dmg`, chép app ra thư mục tạm, chạy `Boxherd version`.
- Test API cho nút token với lệnh mở giả; không chạy `setup-token` trong test.
- `make check` và `make e2e` pass.
