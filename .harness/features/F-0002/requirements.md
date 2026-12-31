# F-0002 · Requirements · r11

Generated from [spec.md](../../../docs/specs/F-0002/spec.md). Edit the source and sync.

| REQ | Requirement | Dimension | Source | Quote |
| --- | --- | --- | --- | --- |
| REQ-0002-01 | Show five addressable views, shared search and a persistent player in the supplied responsive light and dark design. | Display | SPEC §§1–2 and screenshots | Đổi mục không ngắt nhạc |
| REQ-0002-02 | Search accent-insensitively and play real library audio with remembered settings. | Input | SPEC §§1–2 | Tìm không phân biệt hoa thường và dấu tiếng Việt |
| REQ-0002-03 | Queue and report real YouTube downloads with validation, recovery, retries, and history. | Integration | SPEC §§3,8–9 | Hàng chờ lưu ở máy chủ |
| REQ-0002-04 | Manage library files, recoverable trash, and covers using real local state. | State | SPEC §§2,4,9 | Chỉ ghi khi bấm Dùng N ảnh |
| REQ-0002-05 | Safely replace a version while retaining the original until the candidate opens. | State | SPEC §5 | Bản cũ chỉ bị thay sau khi bản mới tải xong và mở được |
| REQ-0002-06 | Compare and synchronize real targets using the direction and conflict rules. | Integration | SPEC §§6,9 | Chép xong hết mới tới xóa |
| REQ-0002-07 | Validate and save real settings and reflect failures without losing previous values. | State | SPEC §§7,9 | Lưu lỗi thì trả về giá trị cũ và báo |
| REQ-0002-10 | Move music and its catalog to a chosen folder, with the original library intact if copying or committing fails. | State | SPEC §7 | Chuyển lỗi giữa chừng thì vẫn dùng thư mục cũ |
| REQ-0002-13 | Keep the player at its normal size outside the Settings scroll area and show a neutral waveform when idle. Let the header use the full viewport and fit the search hint. | Display | User screenshot and feedback | thanh now playing đè lên luôn UI ở dưới |
| REQ-0002-14 | Keep the Sync preview readable when it has no rows. | Display | User screenshot and feedback | khung trống min height |
| REQ-0002-15 | Stack Settings cards at a consistent gap in both columns and in narrow layouts. | Display | User screenshot and prototype | chỗ thì trống chỗ thì tụt |
| REQ-0002-16 | Use a green keyboard focus indicator on the waveform and no outline on pointer seek. | Display | User screenshot and feedback | ko thích thanh viền xanh blue |
| REQ-0002-17 | Keep keyboard focus inside the playlist picker and return it to search when closed. | Display | AGENT.md | hộp thoại giữ focus bên trong |
| REQ-0002-18 | Keep a 1,000-song library scrollable and searchable. | Display | AGENT.md | Danh sách 1.000 bài cuộn mượt |
| REQ-0002-19 | Match the prototype's segmented USB and Google Drive switch, and show target capacity and actual planned actions. | Display | Prototype and user screenshots | style, kích thước |
| REQ-0002-20 | Keep search borderless when focused and show downloader updates in the System card. | Display | User screenshots | ko cần viền khi focus vào input |
| REQ-0002-21 | Size the batch cover dialog to the available space and show crop ratios in one segmented control. | Display | Prototype and user screenshots | tăng chiều rộng tự động với max width |
| REQ-0002-22 | Get a song from YouTube again with one click on its row. Use its own link, or search by name when it has none or the video is gone. Replace it only with a video whose title and length match, keep the quality, and otherwise ask for the link. | Integration | User request | thêm 1 nút tải lại trên từng bài ấy, nhấn 1 phát thì nó sẽ tìm bài đó bằng tên |
| REQ-0002-08 | Exercise at least 90% of statements in each of the Go and JavaScript codebases. | Integration | User coverage requirement | test bao phủ toàn bộ dự án yêu cầu đạt 90% trở lên nhé |
