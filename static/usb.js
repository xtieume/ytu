'use strict';

// Music only: a drive may also hold dash cam or phone videos.
const usbAudio = ['mp3', 'm4a', 'aac', 'ogg', 'flac', 'wav', 'oga', 'opus'];
// internal/music_files.go keeps the same list for the server.
const usbSystemFolders = ['@eadir', '#recycle', '#snapshot', '@recycle', '$recycle.bin', 'recycler', 'system volume information', 'lost+found'];

// Yields [path, handle] for audio at every depth. An unreadable folder throws, so it never looks empty.
async function* usbFiles(directory, parent = '') {
  for await (const [name, handle] of directory.entries()) {
    if (name.startsWith('.')) continue;
    if (handle.kind === 'directory') {
      if (!usbSystemFolders.includes(name.toLowerCase())) yield* usbFiles(handle, parent + name + '/');
    } else if (name.includes('.') && usbAudio.includes(name.split('.').pop().toLowerCase())) yield [parent + name, handle];
  }
}

// The cover inside an MP3, as a Blob that still points at the drive, or undefined.
// Only the tag at the start is read, not the song.
async function usbCover(file) {
  const bytes = async (from, length) => new Uint8Array(await file.slice(from, from + length).arrayBuffer());
  const seven = (data, at) => data[at] * 2 ** 21 + data[at + 1] * 2 ** 14 + data[at + 2] * 2 ** 7 + data[at + 3];
  const head = await bytes(0, 10);
  const version = head[3];
  if (String.fromCharCode(...head.slice(0, 3)) !== 'ID3' || version < 2 || version > 4 || head[5]) return;
  const size = seven(head, 6);
  if (size > 10 * 1024 * 1024) return;
  const tag = await bytes(10, size);
  const header = version === 2 ? 6 : 10, letters = version === 2 ? 3 : 4;
  for (let at = 0; at + header < tag.length && tag[at];) {
    const length = version === 4 ? seven(tag, at + 4)
      : version === 3 ? new DataView(tag.buffer).getUint32(at + 4) : tag[at + 3] * 65536 + tag[at + 4] * 256 + tag[at + 5];
    const start = at + header, end = start + length;
    if (end > tag.length) return;
    if (['APIC', 'PIC'].includes(String.fromCharCode(...tag.slice(at, at + letters)))) {
      // The type and description before the picture vary in length, so look for the picture itself.
      const text = String.fromCharCode(...tag.slice(start, Math.min(end, start + 1024)));
      const found = /\xff\xd8\xff|\x89PNG|RIFF[^]{4}WEBP/.exec(text);
      return found ? file.slice(10 + start + found.index, 10 + end) : undefined;
    }
    at = end;
  }
}

// Resolves a path to the folder that holds it and the file name in that folder.
async function usbPlace(directory, file, create = false) {
  const folders = file.split('/');
  const name = folders.pop();
  for (const folder of folders) directory = await directory.getDirectoryHandle(folder, { create });
  return [directory, name];
}

// Chrome leaves out files and folders with these characters in the name, and does not say so.
const usbOddCharacters = /[|?:"*<>\\\p{Cc}\p{Cf}]/gu;
const usbWide = { '|': '｜', '?': '？', ':': '：', '"': '＂', '*': '＊', '<': '＜', '>': '＞', '\\': '＼' };
const usbCleanPath = file => file.split('/').map(name => name.replace(usbOddCharacters, found => usbWide[found] || '').trim()).join('/');

// A dropped folder can also be listed through the older entries API, which has every name.
async function* usbEntries(entry, parent = '') {
  const reader = entry.createReader();
  for (;;) {
    const children = await new Promise((resolve, reject) => reader.readEntries(resolve, reject));
    if (!children.length) return;
    for (const child of children) {
      if (child.name.startsWith('.')) continue;
      if (child.isDirectory) {
        if (!usbSystemFolders.includes(child.name.toLowerCase())) yield* usbEntries(child, parent + child.name + '/');
      } else if (child.name.includes('.') && usbAudio.includes(child.name.split('.').pop().toLowerCase())) yield [parent + child.name, child];
    }
  }
}

// Finds the name for a clean copy, and whether that copy is there already.
async function usbCleanCopy(directory, file, bytes) {
  const clean = usbCleanPath(file);
  for (let number = 1; ; number++) {
    const name = number === 1 ? clean : clean.replace(/(\.[^.]*)$/, ' (' + number + ')$1');
    try {
      const [folder, last] = await usbPlace(directory, name);
      if ((await (await folder.getFileHandle(last)).getFile()).size === bytes) return { name, done: true };
    } catch (error) {
      if (error.name === 'NotFoundError') return { name, done: false };
      throw error;
    }
  }
}

// Lists the music on a dropped drive that the browser hides from ytu.
async function usbHiddenFiles(entry, directory) {
  const seen = new Set(), hidden = [];
  for await (const [file] of usbFiles(directory)) seen.add(file);
  for await (const [file, item] of usbEntries(entry)) {
    if (seen.has(file) || usbCleanPath(file) === file) continue;
    const source = await new Promise((resolve, reject) => item.file(resolve, reject));
    if (source.size) hidden.push({ file, source, ...await usbCleanCopy(directory, file, source.size) });
  }
  return hidden;
}

async function copyHiddenUSBFile(directory, { name, source }) {
  const [folder, last] = await usbPlace(directory, name, true);
  if (!await copyMissingUSBFile(folder, { file: last, bytes: source.size }, async () => new Response(source.stream()))) throw Error('sync_plan_changed');
  await checkUSBCopy(folder, last, source);
}

async function removeUSBFile(directory, file) {
  const [folder, name] = await usbPlace(directory, file);
  await folder.removeEntry(name);
}

// The original is removed only after the new copy reads back the same.
async function moveUSBFile(directory, from, to, signal) {
  const [folder, name] = await usbPlace(directory, from);
  const source = await (await folder.getFileHandle(name)).getFile();
  const [target, newName] = await usbPlace(directory, to, true);
  const copied = await copyMissingUSBFile(target, { file: newName, bytes: source.size }, async () => new Response(source.stream()), signal);
  if (!copied) throw Error('sync_plan_changed');
  await checkUSBCopy(target, newName, source);
  // Stopping here would leave two copies, so a checked move always finishes.
  await folder.removeEntry(name);
}

// A copy that does not read back the same is removed.
async function checkUSBCopy(target, newName, source) {
  const copy = await (await target.getFileHandle(newName)).getFile();
  const step = 4 * 1024 * 1024;
  for (let at = 0; at < source.size || copy.size !== source.size; at += step) {
    const [before, after] = await Promise.all([source, copy].map(async file => new Uint8Array(await file.slice(at, at + step).arrayBuffer())));
    if (copy.size !== source.size || before.some((byte, index) => byte !== after[index])) {
      await target.removeEntry(newName);
      throw Error('sync_io');
    }
  }
}

async function copyMissingUSBFile(directory, track, request = fetch, signal) {
  try {
    await directory.getFileHandle(track.file);
    return false;
  } catch (error) {
    if (error.name === 'TypeMismatchError') return false;
    if (error.name !== 'NotFoundError') throw error;
  }

  const response = await request('/api/audio?' + new URLSearchParams({ file: track.file }));
  if (!response.ok || !response.body) throw new Error('Audio unavailable');

  let created;
  try {
    created = await directory.getFileHandle(track.file, { create: true });
    // Another app may have copied this track while the NAS request was in flight.
    if ((await created.getFile()).size > 0) {
      await response.body.cancel();
      return false;
    }
    const writable = await created.createWritable({ mode: 'exclusive' });
    let size = 0;
    const count = new TransformStream({
      transform(chunk, controller) {
        size += chunk.byteLength;
        controller.enqueue(chunk);
      },
      flush() {
        if (track.bytes !== undefined && size !== track.bytes) throw Error('USB copy size mismatch');
      },
    });
    await response.body.pipeThrough(count).pipeTo(writable, { signal });
    return true;
  } catch (error) {
    if (!response.body.locked) await response.body.cancel().catch(() => {});
    if (created) {
      try {
        const current = await directory.getFileHandle(track.file);
        if (await current.isSameEntry(created) && (await current.getFile()).size === 0) {
          await directory.removeEntry(track.file);
        }
      } catch { /* The drive may have been removed. */ }
    }
    throw error;
  }
}

function usbPreference(mode, handle) {
  return new Promise((resolve, reject) => {
    const open = indexedDB.open('ytu-usb', 1);
    open.onupgradeneeded = () => open.result.createObjectStore('settings');
    open.onerror = () => reject(open.error);
    open.onsuccess = () => {
      const database = open.result;
      const transaction = database.transaction('settings', mode);
      const store = transaction.objectStore('settings');
      const request = mode === 'readonly' ? store.get('directory') : store.put(handle, 'directory');
      transaction.oncomplete = () => {
        database.close();
        resolve(request.result);
      };
      transaction.onabort = () => {
        database.close();
        reject(transaction.error);
      };
    };
  });
}

if (typeof module !== 'undefined') module.exports = { copyMissingUSBFile, moveUSBFile, usbCover, usbFiles };
