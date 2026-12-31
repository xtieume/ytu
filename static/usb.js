'use strict';

const usbAudio = ['mp3', 'm4a', 'aac', 'ogg', 'flac', 'wav', 'oga', 'opus', 'mp4', 'webm'];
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

// Resolves a path to the folder that holds it and the file name in that folder.
async function usbPlace(directory, file, create = false) {
  const folders = file.split('/');
  const name = folders.pop();
  for (const folder of folders) directory = await directory.getDirectoryHandle(folder, { create });
  return [directory, name];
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
  const copy = await (await target.getFileHandle(newName)).getFile();
  const step = 4 * 1024 * 1024;
  for (let at = 0; at < source.size || copy.size !== source.size; at += step) {
    const [before, after] = await Promise.all([source, copy].map(async file => new Uint8Array(await file.slice(at, at + step).arrayBuffer())));
    if (copy.size !== source.size || before.some((byte, index) => byte !== after[index])) {
      await target.removeEntry(newName);
      throw Error('sync_io');
    }
  }
  // Stopping here would leave two copies, so a checked move always finishes.
  await folder.removeEntry(name);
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

if (typeof module !== 'undefined') module.exports = { copyMissingUSBFile, moveUSBFile, usbFiles };
