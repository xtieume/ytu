---
id: F-0003
title: "Music folders and genre sorting"
revision: 16
issue: null
allowed_paths: [static/**, internal/**, main.go, main_test.go, README.md, README.en.md, tests/**, docs/specs/F-0003/**, .harness/features/F-0003/**, .harness/index.json]
required_checks: [go-test, usb-test, ui-test, go-vet, go-build, coverage]
risk: high
---

## Overview

ytu read only the top level of the music folder, the USB drive and Google Drive. Tracks in subfolders were ignored, copied again, or offered for deletion. This change makes every part of ytu read subfolders and adds a "Sắp xếp" (Sort) action that files tracks into genre folders.

## Source

User, 2026-12-30: "ví dụ ở usb nó có nhiều sub folder thì sao nhỉ, hiện tại nếu đồng bộ lên nas có đồng bộ chuẩn ko và ngược lại thì sao, tao muốn thêm 1 nút trên UI gọi là nút sắp xếp, nó sẽ tự động sắp xếp đề xuất tên folder phù hợp với thể loại nhạc, các tên folder thì chỉ đơn giản vài loại folder thôi hoặc tao có thể tạo thể loại folder chẳng hạn ?"

Proposal given to the user, who then answered "tự làm tự test tự nghĩ các case ra đi nhé" (2026-12-30):

- One folder level and one genre per track. Built in: Nhạc trẻ, Remix, Bolero, Rap, Lofi, Không lời, Khác. The user can add, rename and delete genres.
- Sort only shows a table of suggestions. The user edits each one with a dropdown, then applies. Undo is available.
- The guess uses, in order: the user's earlier choice for the same artist, the genre tag in the file, keywords in the title and channel. Unsure means Khác.
- The library can be filtered by genre. A folder can be chosen for a new download.
- The library and sync read subfolders and keep the structure on NAS, USB and Drive. The same track in different folders is offered as a move, not copied again. The NAS layout wins unless "Về thư viện" is chosen.

## Decisions

- Reading works at any depth, so no track in a deeper folder can look missing. Sort creates one level.
- A track at the top level is "not sorted yet". It has no opinion about its place: sync never proposes to pull a sorted track out of its folder to match an unsorted one. In merge mode the sorted side wins; in a one-way mode that cannot change the unsorted side, the row is skipped.
- Folder names compare without case, accents or Unicode form, so one folder never bounces between spellings.
- A genre can be deleted only when no audio file is left on disk under its folder. A track in the trash does not block it. **Khác** is fixed: it cannot be renamed or deleted, because suggestions fall back to it.
- System folders are never read: names starting with a dot, @eaDir, #recycle, #snapshot, @Recycle, $RECYCLE.BIN, RECYCLER, System Volume Information, lost+found. Linked folders are not followed.
- Sync covers music only: mp3, m4a, aac, ogg, oga, opus, flac and wav. Videos (mp4, webm) stay where they are on both sides, because a drive may also hold dash cam or phone recordings.
- USB drives are slow, so the browser reads a file for its digest only when its size equals that of another track, and keeps the digest until the file's path, size or time changes.
- Chrome leaves out USB files and folders whose name holds one of | ? : " * < > \ or a hidden character, and does not say so. When the drive is dropped onto the Sync page, ytu lists that music and can write a copy with a usable name, checked byte by byte. A page may not delete the old file, so ytu names the files to delete by hand. Names that ytu writes to a drive have no hidden characters.
- The browser reads covers from the drive one file at a time, only for rows in view, and only the tag at the start of the file. Tracks in other formats keep the icon.
- An existing file is never overwritten by a move or a copy. The newcomer gets " (2)" and so on. Undo follows the same rule when the old place is taken.
- The genre of a track is the first folder in its path. Folders that are not genres still appear in the library filter.
- Sort works on the server library only. It offers the tracks at the top level; a checkbox also shows sorted ones, which keep their folder unless the user changes it.
- Undo covers the last Apply.
- A track moved by another program is matched only when exactly one candidate fits. Otherwise it is treated as a new track.
- An extra identical copy is skipped by default. A sync mode that deletes extras may still offer it for deletion, because one copy always stays. When neither copy is on the other side yet, one is sent, and a copy in a folder goes before one at the top level.
- Adding a genre whose folder already exists takes that folder over. Only a rename onto an existing folder is refused.
- An artist whose tracks are all in **Khác** gives no clue.
- A queued download whose genre was renamed or deleted meanwhile lands at the top level.
- "Keep both" is a choice to have two songs. Without it, one video in two qualities is one track that sync can replace.
- For a USB file too large for a digest, the same size and the same name count as the same file. Each file is paired with at most one file on the other side. The exact name is paired first, then the name without " (2)" and without characters a USB drive rejects, because a copy may have changed them. A large file left without a partner is its own track, even when its name looks like another one. Only equal digests make two files on one side copies of each other.
- One file belongs to one song. When a track moves to a place where the library still lists a song whose file is gone, that lost entry is dropped.
- The library remembers the files of each song that sync has seen. A target that still holds one of those files has an older version of the same track, also when the song now comes from another video. The library's file counts as the better one, and a spare copy of the older file is not copied back. This holds only for changes that ytu made. When another program changed the file, it may be another recording, so both are kept. Drive files carry the video ID of the song, and that ID still pairs them; Drive keeps the earlier revision of a file that sync updates.
- A spare copy of a version that sync replaces, without that history, is the last one of its version. It is sent as its own track.
- A song received or downloaded at the path of a song whose file is gone is that song again when the video ID agrees. Without a video ID on both sides, the size or a remembered file must agree. Otherwise it is a new song and the lost entry is dropped.
- Drive stores the first 100 bytes of a title or artist. The full text is kept when the file name or the tag has it.
- One row changes one side. When a better version replaces a file whose other side is in another folder, the next sync offers that move.
- When a file appears at the destination after the plan was made, that row fails and the file stays.
- A finished download that meets a taken name gets its video ID instead of a number. A genre is not renamed onto an existing folder at all.
- A move on a USB drive that was already verified always finishes, even when the user stops.
- Copying a different track to a name that is taken keeps both.

Independent review on 2026-12-30 found unclear wording in REQ-05, 06, 09, 10, 12, 13, 14, 16 and 20. The decisions above and the texts below settle it. REQ-24 to REQ-26 were added. The second review the same day added REQ-27 and settled the wording of REQ-07, 08, 12, 14, 21 and 26. The next review settled REQ-08, 14, 24 and 27 with the rules above for large files, existing folders and "keep both". The third review rebuilt the rule for large files, which two decisions had stated differently.

## Requirements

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

## Out of scope

Guessing genre from sound. More than one genre per track. Folders created in the Drive web interface, which the drive.file permission hides from ytu.
