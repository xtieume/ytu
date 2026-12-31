<div align="center">

<img src="static/mark.svg" width="96" height="96" alt="Biểu tượng ytu">

# ytu

Thư viện nhạc cá nhân: tải từ YouTube, nghe trên trình duyệt, đồng bộ với USB và Google Drive.

[![Release](https://img.shields.io/github/v/release/xtieume/ytu)](https://github.com/xtieume/ytu/releases/latest)
[![Project tests](https://github.com/xtieume/ytu/actions/workflows/test.yml/badge.svg?branch=main)](https://github.com/xtieume/ytu/actions/workflows/test.yml)
[![Go](https://img.shields.io/github/go-mod/go-version/xtieume/ytu?logo=go&logoColor=white)](go.mod)
![Platform](https://img.shields.io/badge/platform-macOS%20%7C%20Linux%20%7C%20Windows%20%7C%20Docker-lightgrey)

**Tiếng Việt** · [English](README.en.md)

<img src="docs/images/library-vi.png" width="800" alt="Thư viện ytu đang phát một bài hát">

</div>

> [!IMPORTANT]
> Bật Basic Auth trước khi mở ytu ra Internet. Khi chưa đặt tài khoản, ai truy cập được địa chỉ này cũng tải, nghe và xóa được nhạc. Xem [Mở ra Internet](#mở-ra-internet).

## Tính năng

- **Tìm hoặc dán link trong cùng một ô.** Gõ tên để tìm trong thư viện, dán link YouTube để xem trước rồi tải.
- **Tải lại một bài bằng một lần bấm.** Nút tải lại trên từng bài dùng link gốc, hoặc tìm trên YouTube theo tên. Chỉ thay khi tên và độ dài khớp; bản cũ nằm trong `.trash` 30 ngày.
- **Tải MP3, MP4, WEBM.** MP3 128, 192 hoặc 320 kbps (mặc định 128 kbps); video 720p, 1080p hoặc cao nhất. Tải cả playlist và chọn từng bài.
- **Lỗi rõ ràng.** Mỗi lỗi có câu giải thích và nút **Xem lỗi thật** để đọc nguyên văn thông báo của `yt-dlp`.
- **Nghe ngay trên trình duyệt.** Yêu thích, hàng chờ, phát ngẫu nhiên, lặp lại và sóng nhạc.
- **Ảnh bìa.** Lấy ảnh từ YouTube, đổi và cắt ảnh, gắn thẳng vào file MP3.
- **Xóa nhầm vẫn lấy lại được.** Bài đã xóa được giữ 30 ngày, có nút **Hoàn tác**.
- **Sắp xếp theo thể loại.** ytu đề xuất thư mục cho từng bài, bạn sửa lại nếu cần rồi áp dụng. Có nút **Hoàn tác**.
- **Đồng bộ hai chiều với USB và Google Drive.** Xem trước từng việc chép hoặc xóa rồi mới chạy.
- **Giao diện sáng, tối, Tiếng Việt và English.** Đổi bằng hai nút trên đầu trang.
- **Một file chạy duy nhất.** Có sẵn Docker Compose cho máy chủ và NAS Synology.

<p align="center">
  <img src="docs/images/link-vi.png" width="49%" alt="Dán link YouTube và chọn định dạng">
  <img src="docs/images/library-dark-vi.png" width="49%" alt="Giao diện tối">
</p>

## Cài đặt

### Docker (khuyên dùng)

```sh
git clone https://github.com/xtieume/ytu.git
cd ytu
docker compose up -d --build
```

Mở `http://localhost:8080`. Image đã có sẵn `yt-dlp`, `ffmpeg` và `deno`. Cài đặt nằm trong volume `ytu-data`, nhạc nằm trong `ytu-downloads`.

### File chạy sẵn

1. Cài [`yt-dlp`](https://github.com/yt-dlp/yt-dlp/releases) và [`ffmpeg`](https://ffmpeg.org/download.html). Trên macOS: `brew install yt-dlp ffmpeg`.
2. Tải ytu ở [bản phát hành mới nhất](https://github.com/xtieume/ytu/releases/latest).
3. Cấp quyền rồi chạy (macOS, Linux):

   ```sh
   chmod +x ytu
   ./ytu
   ```

Trình duyệt tự mở `http://localhost:8080`. Đóng tab không tắt ytu; chạy lại lệnh sẽ mở bản đang chạy. Bấm `Ctrl+C` để tắt.

### NAS Synology

Tạo trước thư mục dữ liệu và thư mục nhạc, tài khoản NAS phải ghi được vào cả hai. Đặt file `.env` cạnh `compose.yaml`:

```dotenv
YTU_UID=1026
YTU_GID=100
YTU_DATA_SOURCE=./data
YTU_DOWNLOADS_SOURCE=/volume1/Locals
YTU_AUTH_USER='ytu'
YTU_AUTH_PASSWORD='thay-bang-mat-khau-dai'
```

```sh
docker compose -f compose.yaml -f compose.synology.yaml up -d --build
```

> [!NOTE]
> NAS chip ARM có thể mất khoảng 30 giây để mở một link, vì phải giải mã trình phát của YouTube.

## Cấu hình

Đặt các biến trong `.env` và để quyền `0600`. Git đã bỏ qua file này.

| Biến | Mặc định | Tác dụng |
| --- | --- | --- |
| `YTU_PORT` | `8080` | Cổng trên máy chủ |
| `YTU_BIND_IP` | `127.0.0.1` | Địa chỉ lắng nghe; đặt IP LAN nếu muốn vào từ máy khác |
| `YTU_AUTH_USER`, `YTU_AUTH_PASSWORD` | – | Tài khoản Basic Auth, phải đặt cả hai |
| `YTU_DATA_SOURCE` | `ytu-data` | Nơi lưu cài đặt, lịch sử và nhật ký |
| `YTU_DOWNLOADS_SOURCE` | `ytu-downloads` | Thư mục nhạc |
| `YTU_DRIVE_*` | – | Kết nối [Google Drive](#google-drive) |

Khi chạy file trực tiếp:

| Tùy chọn | Mặc định | Tác dụng |
| --- | --- | --- |
| `-port` | `8080` | Cổng HTTP |
| `-output` | `~/Downloads/ytu` | Thư mục nhạc |
| `-concurrency` | `3` | Số lượt tải cùng lúc |
| `-no-browser` | – | Không tự mở trình duyệt |
| `-data-dir` | – | Nơi lưu cài đặt và lịch sử |

### Mở ra Internet

Đặt Basic Auth, rồi đưa ytu ra sau một reverse proxy HTTPS hoặc Cloudflare Tunnel. Proxy phải giữ nguyên `Host`, chuyển tiếp header `Authorization` và cho phép WebSocket.

## Sắp xếp

Bấm **Sắp xếp** trong Thư viện để xem các bài chưa có thư mục. Mỗi bài có một thể loại đề xuất, dựa trên ca sĩ bạn đã xếp trước đó, thẻ thể loại trong file rồi đến tên bài. Bài chưa đoán được sẽ vào **Khác**. File chỉ được chuyển sau khi bạn bấm **Xếp**.

Thể loại có sẵn: Nhạc trẻ, Remix, Bolero, Rap, Lofi, Không lời, Khác. Thêm, đổi tên hoặc xóa trong mục **Thể loại**; thể loại còn bài thì không xóa được. Khi tải bài mới, bạn cũng chọn được thư mục.

## Đồng bộ

<p align="center">
  <img src="docs/images/sync-vi.png" width="800" alt="So sánh thư viện với Google Drive">
</p>

### USB

Trình duyệt bỏ qua file có ký tự lạ trong tên, ví dụ `|`, mà không báo. Kéo USB thả vào trang **Đồng bộ** để ytu tìm các bài đó và tạo bản có tên hợp lệ. Bản tên cũ phải xóa tay.

Dùng Chrome hoặc Edge trên máy đang cắm USB, mở ytu qua HTTPS hoặc `localhost`. Vào **Đồng bộ**, chọn thư mục trên USB, xem lại danh sách rồi bấm **Đồng bộ ngay**. Bài nào xong thì cuối dòng có dấu tick. Giữ tab mở đến khi xong, và tháo USB bằng hệ điều hành trước khi rút.

### Thư mục con

ytu chỉ đồng bộ file nhạc, video được bỏ qua. ytu đọc nhạc trong mọi thư mục con ở cả hai bên và chép vào đúng thư mục đó ở bên kia. Bài nằm khác thư mục được chuyển chỗ, không bị chép thêm bản nữa. Cách xếp trong thư viện được ưu tiên; chọn **Về thư viện** để làm theo USB hoặc Drive. Bài chưa xếp không bao giờ kéo bài đã xếp ra khỏi thư mục.

### Google Drive

1. Tạo project trong [Google Cloud Console](https://console.cloud.google.com/) và bật **Google Drive API**.
2. Trong **Google Auth Platform**, tạo client loại **Web application** với redirect URI `https://<tên miền>/api/google/callback`.
3. Thêm email của bạn vào **Audience → Test users**.
4. Điền bốn biến sau vào `.env` rồi khởi động lại. Tạo khóa bằng `openssl rand -base64 32`.

   ```dotenv
   YTU_DRIVE_CLIENT_ID='…'
   YTU_DRIVE_CLIENT_SECRET='…'
   YTU_DRIVE_REDIRECT_URL='https://music.example.com/api/google/callback'
   YTU_DRIVE_TOKEN_KEY='…'
   ```

5. Vào **Đồng bộ → Google Drive** và bấm **Kết nối Google Drive**. Ảnh đại diện của tài khoản hiện trên đầu trang khi kết nối xong.

Nhạc được lưu trong thư mục `ytu` trên Drive. Muốn dùng thư mục khác, đặt `YTU_DRIVE_FOLDER_ID`.

> [!NOTE]
> Khi app Google còn ở chế độ **Testing**, Google bắt đăng nhập lại sau mỗi 7 ngày. Chuyển app sang **In production** để bỏ giới hạn này.

## Quyền riêng tư

- Nhạc, lịch sử và cài đặt nằm trên máy của bạn. ytu không có máy chủ trung gian.
- ytu chỉ thấy các file Drive do chính nó tạo hoặc được bạn mở bằng nó (quyền `drive.file`).
- Token Google được mã hóa trước khi ghi ra đĩa. Bấm **Đăng xuất Google Drive** để gỡ kết nối; file trên Drive vẫn còn.

## Xử lý sự cố

**"Sign in to confirm you're not a bot"**: YouTube cần một phiên đã đăng nhập. Thêm dòng sau vào `~/.config/yt-dlp/config` (Windows: `%APPDATA%\yt-dlp\config.txt`) để `yt-dlp` dùng cookie của trình duyệt. Cách này dành cho bản chạy trực tiếp, không dành cho Docker.

```
--cookies-from-browser chrome
```

**Video dành cho hội viên hoặc riêng tư**: ytu không tải được. Bấm **Xem lỗi thật** để biết lý do.

## Phát triển

Backend viết bằng Go, giao diện là JavaScript thuần, không cần bước build riêng.

```sh
go build -o ytu .
npm ci && npx playwright install chromium
./scripts/harness gate test
./scripts/harness gate lint
```

Bài test cần `ffmpeg`. Độ phủ tối thiểu là 90% cho Go và cho JavaScript. Quy trình làm việc: [.harness/workflow.md](.harness/workflow.md).

## Giấy phép

MIT.

---

<sub>ytu là dự án độc lập, không liên kết với YouTube hay Google. Chỉ tải nội dung bạn có quyền sử dụng.</sub>
