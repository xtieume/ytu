# Đặc tả ytu

Khi bản mẫu và file này khác nhau: hình theo bản mẫu, hành vi theo file này.

## 1. Khung chung

- 5 mục: Thư viện, Yêu thích, Đồng bộ, Lịch sử, Cài đặt. Mỗi mục có địa chỉ riêng, bấm Back của trình duyệt phải chạy đúng.
- Thanh phát luôn ở dưới. Đổi mục không ngắt nhạc.
- Ô trên đầu vừa tìm vừa nhận link. Chữ bắt đầu bằng `http://`, `https://` hoặc có `youtu` là link, còn lại là tìm trong thư viện. Tìm không phân biệt hoa thường và dấu tiếng Việt.
- Nhớ trong trình duyệt: giao diện, âm lượng, trộn bài, lặp lại, bài và giây đang nghe. Trình duyệt chặn tự phát thì hiện nút phát, không báo lỗi.

## 2. Thư viện và phát nhạc

- Bấm tên hoặc ảnh để phát. Bấm nhãn chất lượng ("MP3 128") mở **Tải lại bản khác**. Bấm "⋯" hoặc nút ảnh trên bìa mở **Ảnh bìa**.
- Hàng chờ được ưu tiên trước thứ tự thư viện. Bài mất file thì bỏ qua khi tự chuyển bài.
- "Bài trước": đã nghe quá 4 giây thì về đầu bài, chưa thì lùi bài.
- Xóa bài: chuyển file vào thư mục `.trash` trong thư mục nhạc, hiện thông báo có nút **Hoàn tác** trong 8 giây. Tự dọn sau 30 ngày. Xóa bài đang phát thì dừng nhạc.
- Bài mất file vẫn nằm trong danh sách, có đánh dấu. Chỉ người dùng mới được xóa nó.

## 3. Tải từ link

1. Dán link → "Đang đọc link" → hiện tên, kênh, ảnh, chọn loại và chất lượng (lấy mặc định từ Cài đặt).
2. Đọc quá 15 giây thì báo lỗi mạng, có nút thử lại.
3. Link có `list=`: hỏi **Chỉ bài này** hay **Cả N bài**. Trong danh sách, bài đã có thì bỏ qua, bài hỏng thì ghi lỗi riêng và tải tiếp bài khác.
4. Nhận ra bài đã có bằng **mã video YouTube**, không dựa vào tên.
5. Trạng thái một lượt tải: `queued → downloading → converting → done`, hoặc `failed`, `canceled`. Hủy lúc nào cũng được và phải xóa file dở.
6. Tải vào file tạm, xong hết mới đổi tên sang file thật.
7. Lỗi mạng tự thử lại 3 lần, giãn cách tăng dần. Lỗi riêng tư, bị gỡ, giới hạn tuổi, chặn vùng thì không thử lại.
8. Hàng chờ lưu ở máy chủ. Khởi động lại thì chạy tiếp.

## 4. Ảnh bìa

**Từng bài.** Ô tìm điền sẵn tên bài. Kết quả gồm ảnh từ YouTube và các nguồn tìm được. "Chọn từ máy" nhận JPG, PNG, WebP tối đa 10 MB, máy chủ phải kiểm tra lại bằng nội dung file chứ không tin đuôi file.

**Hàng loạt.** Nút "Tải ảnh bìa" ở đầu Thư viện.

- Mở ra chọn sẵn tất cả. Ô "Chọn tất cả" có ba trạng thái: hết, một phần (gạch ngang), không bài nào.
- "Tìm N ảnh" chạy lần lượt, bài nào xong hiện ngay ảnh cũ và ảnh mới cạnh nhau. "Dừng" giữ lại phần đã tìm được.
- Nút xoay ở mỗi dòng đổi sang ảnh khác. Bài không thấy ảnh hiện "Không thấy", nút kính lúp mở tìm tay. Bài đó giữ ảnh cũ.
- Chỉ ghi khi bấm "Dùng N ảnh". Ghi lỗi bài nào thì báo bài đó, các bài khác vẫn xong.

**Tỉ lệ.** Mặc định 1:1. Có 4:3, 16:9 và tự nhập (số nguyên 1 đến 100 mỗi bên).

- Cắt từ giữa ảnh, không bóp méo, không chèn viền. Ảnh nhỏ hơn thì không phóng to.
- Tỉ lệ áp dụng cho ảnh lưu và nhúng vào file. Trong giao diện, bìa luôn hiện vuông.
- Lưu ảnh gốc riêng để đổi tỉ lệ sau này không mất chất lượng. Nhớ tỉ lệ đã chọn lần trước.
- Nếu Cài đặt bật "Nhúng ảnh bìa vào MP3" thì ghi vào thẻ ID3, cạnh dài tối đa 1200px.

## 5. Tải lại bản khác

- Hiện bản đang có và bản mới cạnh nhau: loại, chất lượng, dung lượng ước tính (`giây × kbps ÷ 8000` ra MB).
- Trùng bản đang có thì khóa nút. Kém hơn thì cảnh báo, vẫn cho tải.
- Nâng số kbps **không làm nhạc hay hơn bản gốc trên YouTube**, chỉ làm file nặng hơn. Câu nhắc này phải giữ. Nếu đọc được bitrate của nguồn thì hiện thẳng số đó.
- Sửa được link nguồn, để thay bằng video khác của cùng bài.
- Bản cũ chỉ bị thay sau khi bản mới tải xong và mở được. Lỗi giữa chừng thì bản cũ còn nguyên.
- "Giữ lại bản cũ": giữ cả hai file, thư viện có một bài, bản mới là bản phát. Không tick thì bản cũ vào `.trash`.
- Giữ nguyên yêu thích, ảnh bìa, vị trí trong danh sách.

## 6. Đồng bộ

So sánh theo mã video. File không có mã thì theo tên bài + ca sĩ đã chuẩn hóa, lệch thời lượng tối đa 2 giây.

Mỗi bài rơi vào một trong bốn loại: chỉ có trong thư viện (`L`), chỉ có bên kia (`R`), cả hai bên nhưng khác bản (`diff`), giống nhau (`same`).

| Loại | Hai chiều | Sang USB/Drive | Về thư viện |
|---|---|---|---|
| `L` | chép sang | chép sang | bỏ qua, hoặc **xóa trong thư viện** nếu tick "Xóa bài thừa" |
| `R` | chép về | bỏ qua, hoặc **xóa bên kia** nếu tick "Xóa bài thừa" | chép về |
| `diff` | theo luật "Nếu hai bản khác nhau" | theo luật, việc ngược chiều thành bỏ qua | theo luật, việc ngược chiều thành bỏ qua |
| `same` | không làm gì | không làm gì | không làm gì |

"Nếu hai bản khác nhau": giữ bản chất lượng cao (mặc định, bằng nhau thì lấy bản trong thư viện), giữ bản trong thư viện, giữ bản trên USB/Drive, giữ cả hai bản.

Người dùng sửa được từng dòng:

| Loại | Lựa chọn |
|---|---|
| `L` | chép sang, xóa trong thư viện, bỏ qua |
| `R` | chép về, xóa bên kia, bỏ qua |
| `diff` | chép sang, chép về, giữ cả hai, bỏ qua |

Đổi chiều, đổi luật hoặc đổi nơi đồng bộ thì xóa các sửa tay. Giữ cả hai thì thêm chất lượng vào tên file, ví dụ `Tên bài (MP3 320).mp3`.

**An toàn**

- Kế hoạch tính lại ở máy chủ ngay trước khi chạy. Nếu khác với kế hoạch người dùng đã xem thì dừng và hiện kế hoạch mới.
- Có xóa là phải hỏi, nêu tên bài. Quá 5 bài thì nêu số lượng và 3 tên đầu. Nếu một bên sẽ hết sạch bài thì nói rõ.
- Không bao giờ xóa vì một bên đọc lỗi hoặc trống bất thường. Bên kia không đọc được khác với bên kia trống.
- Tự đồng bộ khi cắm USB hoặc khi có bài mới: chỉ chép, **không bao giờ tự xóa**. Có việc xóa thì chờ người dùng bấm.
- Chép vào file tạm, kiểm tra kích thước, rồi mới đổi tên. Chép xong hết mới tới xóa.
- Xóa trong thư viện: vào `.trash`. Xóa trên Drive: vào thùng rác của Drive. Xóa trên USB: xóa hẳn.
- Dừng giữa chừng: bài đã xong giữ nguyên, bài đang dở thì dọn.
- Mỗi lúc chỉ một lượt đồng bộ. Mở hai tab thì tab kia thấy cùng tiến độ.

**Dung lượng.** Thanh đậm là phần đã dùng sau khi đồng bộ, số `+` `−` là phần thay đổi. Phải kiểm tra cả hai bên, tính cả file tạm. Thiếu chỗ thì khóa nút và nói thiếu bao nhiêu.

**USB.** Tên file bỏ các ký tự `\ / : * ? " < > |`. Ổ FAT32 không chứa được file từ 4 GB trở lên, gặp thì báo riêng bài đó. "Tháo USB" chỉ báo xong khi hệ thống đã tháo thật.

**Google Drive.** Dùng OAuth với quyền `drive.file`, nên chỉ thấy file do ytu tạo hoặc người dùng tự chọn. Lưu token ở máy chủ, mã hóa, không gửi xuống trình duyệt. Gặp giới hạn tốc độ thì chờ rồi thử lại. Đăng xuất phải thu hồi token.

## 7. Cài đặt

- Đổi là lưu ngay, không có nút Lưu. Lưu lỗi thì trả về giá trị cũ và báo.
- Tải đồng thời 1 đến 10. Số ngày lưu log 1 đến 90. Giảm số lượt tải thì các lượt đang chạy vẫn chạy nốt.
- Đổi thư mục nhạc: kiểm tra đường dẫn, quyền ghi, dung lượng trước khi cho bấm. Có thể chuyển luôn nhạc cũ sang. Chuyển lỗi giữa chừng thì vẫn dùng thư mục cũ.
- Thư mục là thư mục **trên máy chủ**, không phải máy đang mở trình duyệt.

## 8. Lịch sử

Mới nhất ở trên. Đang tải: Hủy. Lỗi tạm thời: Thử lại. Lỗi vĩnh viễn: Xóa. Đã hủy: Tải lại. "Xóa tất cả" chỉ xóa dòng đã kết thúc, không đụng tới file nhạc và lượt đang chạy.

## 9. Bảng tình huống

Cột khóa dùng cho `index.html#s=…`, ảnh cùng tên trong `screens`.

### Toàn trang

| Khóa | Khi nào | Phải làm |
|---|---|---|
| `mat-ket-noi` | Không gọi được máy chủ | Tự thử lại 2, 4, 8… tối đa 30 giây. Nối lại thì tải lại trạng thái và tự ẩn thanh báo |
| `het-cho` | Ổ nhạc còn dưới 200 MB, hoặc ghi báo hết chỗ | Dừng nhận lượt tải mới, giữ hàng chờ, có chỗ lại thì chạy tiếp |
| `mat-thu-muc` | Thư mục nhạc không tồn tại | **Không** đánh dấu bài bị xóa, không tạo thư mục rỗng thay thế |
| `thieu-ffmpeg` | Không tìm thấy ffmpeg | Khóa MP3 và nhúng ảnh, tải nguyên bản vẫn được |
| `yt-dlp-cu` | Nhiều lượt tải lỗi vì yt-dlp cũ | Nút Cập nhật chạy ở máy chủ, có tiến độ và báo lỗi |

### Thư viện

| Khóa | Khi nào | Phải làm |
|---|---|---|
| `thu-vien-trong` | Chưa có bài | Mời dán link hoặc đồng bộ, khóa nút phát |
| `tim-khong-thay` | Tìm không ra | Nút xóa tìm kiếm |
| `mat-file` | Bài còn trong danh sách nhưng mất file | Chữ đỏ ở dòng đó, nút Tải lại. Bấm phát thì báo, không im lặng |
| `vua-xoa` | Vừa xóa | Hoàn tác khôi phục cả vị trí cũ |

### Link

| Khóa | Khi nào |
|---|---|
| `link-dang-doc` | Đang lấy thông tin |
| `link-sai` | Không phải YouTube |
| `link-rieng-tu`, `link-bi-go`, `link-gioi-han-tuoi`, `link-chan-vung`, `link-truc-tiep` | Theo lỗi yt-dlp trả về. Lỗi lạ thì dùng câu chung và ghi log |
| `link-loi-mang` | Máy chủ không ra được YouTube. Có nút Thử lại |
| `link-danh-sach` | Link là danh sách phát |
| `link-da-co` | Mã video đã có trong thư viện |

### Lịch sử

| Khóa | Khi nào |
|---|---|
| `lich-su-du` | Đủ mọi trạng thái của một lượt tải |

### Đồng bộ

| Khóa | Khi nào | Phải làm |
|---|---|---|
| `usb-chua-cam` | Không thấy ổ rời | Tự nhận khi cắm. Có nhiều ổ thì cho chọn ở hộp chọn thư mục |
| `usb-khong-doc-duoc` | Có ổ nhưng không đọc được | Không bao giờ đề nghị format |
| `usb-bi-rut` | Rút khi đang chép | Dọn file tạm, cắm lại đúng ổ đó (so mã ổ) thì chép tiếp phần còn lại |
| `usb-khoa-ghi` | Ổ chỉ cho đọc | Cho chép về máy |
| `usb-het-cho` | Không đủ chỗ | Khóa nút, nói thiếu bao nhiêu |
| `dong-bo-loi-mot-bai` | Một vài bài lỗi | Các bài khác vẫn xong, thử lại chỉ chạy bài lỗi |
| `dong-bo-giong-nhau` | Không có gì khác | Không hiện nút chạy |
| `dong-bo-hoi-xoa` | Kế hoạch có xóa | Hỏi lại, nêu tên bài |
| `drive-chua-dang-nhap` | Chưa nối tài khoản | Đăng nhập ở cửa sổ mới, bị đóng giữa chừng thì về trạng thái cũ |
| `drive-het-phien` | Token hỏng hoặc bị thu hồi | Giữ nguyên lựa chọn, đăng nhập xong quay lại đúng chỗ |
| `drive-mat-mang` | Mất mạng khi đang chạy | Tự chép tiếp khi có mạng |

### Ảnh bìa, tải lại, thư mục

| Khóa | Khi nào | Phải làm |
|---|---|---|
| `anh-khong-thay` | Tìm không ra ảnh | Gợi ý sửa từ khóa, giữ ảnh cũ |
| `anh-loi-mang` | Nguồn ảnh lỗi | Cho tìm lại |
| `anh-sai-file` | File chọn từ máy không hợp lệ | Kiểm tra ở cả hai đầu |
| `tai-lai-trung-ban` | Chọn đúng bản đang có | Khóa nút. Riêng bài mất file thì vẫn cho tải |
| `tai-lai-kem-hon` | Bản mới thấp hơn | Cảnh báo, không chặn |
| `tai-lai-loi` | Tải lại thất bại | Bản cũ còn nguyên |
| `thu-muc-khong-ghi-duoc` | Đường dẫn sai hoặc không có quyền | Khóa nút, nói lý do |

### Chưa có hình, vẫn phải xử lý

- Hai tab hoặc hai máy cùng mở: trạng thái đồng nhất, tab sau cùng không ghi đè mù.
- Tên bài rất dài, không có ca sĩ, có emoji hoặc chữ Nhật, Hàn.
- Bấm liên tiếp một nút: chỉ tạo một lượt.
- Đang phát bài thì bài đó bị thay, bị xóa hoặc bị đồng bộ ghi đè: phát nốt hoặc dừng êm, không treo.
- Đóng trình duyệt khi đang tải hoặc đồng bộ: máy chủ vẫn chạy tiếp, mở lại thấy đúng tiến độ.
- Người dùng tự chép file nhạc vào thư mục: có nút hoặc lịch quét lại, đọc thẻ trong file.

## 10. Dữ liệu và API gợi ý

Ưu tiên API đang có trong repo. Phần dưới chỉ dùng khi chưa có.

```ts
type Version = { type: 'mp3' | 'mp4' | 'webm'; quality: string; kbps: number; bytes: number }
type Song = { id: string; videoId?: string; title: string; artist: string; seconds: number;
  current: Version; older: Version[]; coverUrl: string; liked: boolean; fileMissing: boolean; addedAt: string }
type Job = { id: string; kind: 'download' | 'redownload' | 'sync' | 'covers' | 'move'; songId?: string;
  status: 'queued' | 'downloading' | 'converting' | 'done' | 'failed' | 'canceled';
  percent: number; error?: { code: string; retryable: boolean } }
type PlanItem = { key: string; left?: Version; right?: Version; kind: 'L' | 'R' | 'diff' | 'same';
  action: 'toRight' | 'toLeft' | 'deleteLeft' | 'deleteRight' | 'both' | 'skip' }
```

| Việc | Gọi |
|---|---|
| Thư viện | `GET /songs`, `PATCH /songs/:id`, `DELETE /songs/:id`, `POST /songs/:id/restore` |
| Phát | `GET /songs/:id/stream`, có hỗ trợ `Range` |
| Đọc link | `POST /links/inspect` |
| Tải, tải lại | `POST /jobs`, `DELETE /jobs/:id`, `POST /jobs/:id/retry` |
| Ảnh bìa | `GET /songs/:id/covers?q=`, `PUT /songs/:id/cover` (kèm `ratio`), `POST /covers/search`, `POST /covers/apply` |
| Đồng bộ | `GET /sync/targets`, `POST /sync/plan`, `POST /sync/run` (kèm mã kế hoạch), `POST /sync/targets/:id/eject` |
| Google | `GET /google/login`, `POST /google/logout` |
| Thư mục | `GET /folders?path=`, `POST /folders/check` |
| Cài đặt, hệ thống | `GET` và `PATCH /settings`, `GET /system`, `POST /system/yt-dlp/update` |
| Tiến độ trực tiếp | `GET /events` (SSE), đứt thì nối lại và tải lại trạng thái |

Lỗi trả về dạng `{ code, retryable }`. Giao diện tự đổi `code` ra câu chữ.

**Bảo mật.** Chỉ nhận link có tên miền YouTube. Gọi yt-dlp và ffmpeg bằng mảng tham số, không ghép chuỗi vào shell. Mọi đường dẫn phải chuẩn hóa và nằm trong các gốc được phép. Nếu mở ra ngoài mạng nhà thì phải có đăng nhập.
