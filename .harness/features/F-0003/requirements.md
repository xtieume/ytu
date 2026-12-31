# F-0003 · Requirements · r16

Generated from [spec.md](../../../docs/specs/F-0003/spec.md). Edit the source and sync.

| REQ | Requirement | Dimension | Source | Quote |
| --- | --- | --- | --- | --- |
| REQ-0003-01 | The library lists audio in subfolders at any depth, and those tracks play and show covers. | State | Proposal | read subfolders |
| REQ-0003-02 | System, hidden and linked folders never appear in the library or in sync on either side. | Input | Decisions | never read |
| REQ-0003-03 | Audio, artwork and sync refuse a path that leaves the music folder or enters a hidden folder. | Security | Decisions | never read |
| REQ-0003-04 | Sync sees subfolder tracks on the server, USB and Drive, and a copy lands in the same folder on the other side, in both directions. | Integration | User; proposal | keep the structure |
| REQ-0003-05 | When both sides have the same track in different genre folders, sync offers a move and no copy. The server layout wins, except with "Về thư viện", where the target layout wins. | Integration | Proposal | chuyển chỗ |
| REQ-0003-06 | Sync never proposes to pull a sorted track out to the top level. In merge mode the unsorted side moves; a one-way mode that cannot change that side skips the row. | Integration | Decisions | no opinion about its place |
| REQ-0003-07 | A track whose only copy on that side is in another folder than on the other side is never proposed for deletion. A folder that cannot be read stops the sync, so its tracks never look missing. | Integration | Proposal | not copied again |
| REQ-0003-08 | An extra identical copy on one side is not copied to the other side, also on the first sync to an empty side. Copies are recognised by digest. | Integration | Proposal | not copied again |
| REQ-0003-09 | A sync move changes the file's folder on the server, USB and Drive. The USB original is removed only after its new copy is verified, and no existing file is overwritten. | Integration | Decisions | never overwritten |
| REQ-0003-10 | Sort suggests a genre in this order: same artist's earlier folder, file tag, keywords, Khác. It says why, the user can change each suggestion, and nothing moves before Apply. | State | Proposal | only shows a table |
| REQ-0003-11 | Apply moves the chosen tracks into their folders and keeps identity, likes, covers and older versions. One failure does not stop the rest and is reported. | State | Proposal | then applies |
| REQ-0003-12 | Undo returns every track of the last Apply to its previous folder and file name. When that name is taken, the track gets " (2)". | State | Proposal | Undo |
| REQ-0003-13 | Built-in genres are present at first. The user can add and rename a genre; renaming moves its folder with the tracks. | State | User; proposal | tạo thể loại folder |
| REQ-0003-14 | A genre without audio files can be deleted; one with tracks cannot, and Khác cannot be renamed or deleted. Empty, path-like and system names are refused, and so is the name of another genre, or a rename onto an existing folder. | Input | Decisions | only when it has no tracks |
| REQ-0003-15 | The library filters by genre and by tracks not sorted yet. | Display | Proposal | filtered by genre |
| REQ-0003-16 | A download can be sent to a genre folder. Without a choice it stays at the top level. | Integration | Proposal | chosen for a new download |
| REQ-0003-17 | A track moved by another program keeps its identity, like and cover when name, size and time are unchanged. | State | Implicit: existing data | keep the structure |
| REQ-0003-18 | A playing or queued track keeps working after it is moved. | State | Implicit: existing behavior | Undo |
| REQ-0003-19 | Restoring a deleted track recreates its folder, and changing the music folder carries the subfolders. | State | Implicit: reversibility | keep the structure |
| REQ-0003-20 | Sort, Undo and genre changes are refused while a sync is running, and the user is told why. A long USB move keeps its sync session. | State | Implicit: concurrency | then applies |
| REQ-0003-21 | A USB file too large for a digest matches the server file with the same name and size, so it is not copied again. Two different large files with one name are both kept and do not multiply. | Integration | Proposal | not copied again |
| REQ-0003-22 | The new screens work in Vietnamese and English, use ytu's own dropdowns, and fit a 390 px screen. | Display | Project rules | |
| REQ-0003-23 | Both READMEs describe subfolder sync and Sort. | Documentation | Project rules | |
| REQ-0003-24 | Folder names that differ only in case, accents or Unicode form count as one folder in sync, at every level. | Integration | Decisions | without case, accents |
| REQ-0003-25 | Sync cannot start while tracks are being moved. | State | Implicit: concurrency | then applies |
| REQ-0003-26 | Sort, Undo, downloads and renames never overwrite an existing file, also when two names differ only in Unicode form. Sort, Undo and sync copies get " (2)", a download gets its video ID, and a genre rename is refused. | State | Decisions | never overwritten |
| REQ-0003-27 | Sync keeps the library in step on the server: a song it deletes can be restored, a song it replaces keeps its like and cover, a song it receives keeps its own details, and one video in two qualities is matched as one track. | State | Implicit: existing data | keep the structure |
| REQ-0003-28 | On the Sync page, an MP3 that is only on the USB drive shows the cover stored in its file. During a sync, each finished row ends with a tick and each failed row with a warning, and the progress stays visible without scrolling. | Display | User, 2026-12-31 | thêm cái tick ở cuối mỗi row khi đồng bộ xong |
| REQ-0003-29 | A USB track larger than 32 MB is sent to the server in parts, so a proxy that limits request size does not block it. The track appears in the library only when it is whole and verified, and an unfinished upload leaves no file. | Integration | User, 2026-12-31 | web thấy dừng ở 257 rồi |
| REQ-0003-30 | With "Giữ bản trên USB", a USB file at the same path as a library song replaces that song instead of adding a second copy, also when no length is known. The earlier library file goes to the hidden `.trash` folder. Every other choice keeps both, so a USB file is never lost. | Integration | Found in a real sync, 2026-12-31 | |
