'use strict';

const { test } = require('node:test');
const assert = require('node:assert/strict');
const { copyMissingUSBFile, usbCover } = require('../static/usb.js');

const track = { file: 'Bài thử & nhạc.mp3' };
const fixture = Buffer.from('synthetic test bytes');

function mockDirectory(existing) {
  let stored = existing;
  const handle = {
    async getFile() { return { size: stored?.length || 0 }; },
    async isSameEntry(other) { return other === handle; },
    async createWritable() {
      return new WritableStream({ write(chunk) { stored = Buffer.from(chunk); } });
    },
  };
  return {
    bytes: () => stored,
    async getFileHandle(name, { create = false } = {}) {
      assert.equal(name, track.file);
      if (stored !== undefined) return handle;
      if (create) {
        stored = Buffer.alloc(0);
        return handle;
      }
      throw new DOMException('Missing', 'NotFoundError');
    },
    async removeEntry() { stored = undefined; },
  };
}

test('sync copies missing files and preserves the existing bytes on repeat sync', async () => {
  const directory = mockDirectory();
  let requests = 0;
  const request = async path => {
    requests++;
    assert.equal(new URL(path, 'http://localhost').searchParams.get('file'), track.file);
    return new Response(fixture);
  };

  assert.equal(await copyMissingUSBFile(directory, track, request), true);
  assert.deepEqual(directory.bytes(), fixture);
  assert.equal(await copyMissingUSBFile(directory, track, request), false);
  assert.equal(requests, 1);
});

test('sync leaves no empty file when the stream fails', async () => {
  const directory = mockDirectory();
  const body = new ReadableStream({
    start(controller) { controller.error(new Error('disconnected')); },
  });
  await assert.rejects(copyMissingUSBFile(directory, track, async () => new Response(body)), /disconnected/);
  assert.equal(directory.bytes(), undefined);
});

test('sync makes no file when a track is unavailable on the NAS', async () => {
  const directory = mockDirectory();
  await assert.rejects(copyMissingUSBFile(directory, track, async () => new Response(null, { status: 404 })));
  assert.equal(directory.bytes(), undefined);
});

test('covers are found in every ID3 version, and damaged tags give none', async () => {
  const jpeg = Buffer.from([0xff, 0xd8, 0xff, 0xe0, 1, 2, 3]);
  const frame = (version, id, body) => {
    const n = body.length;
    return Buffer.concat([Buffer.from(id), version === 2 ? Buffer.from([0, n >> 8, n & 255])
      : version === 3 ? Buffer.from([0, 0, n >> 8, n & 255, 0, 0]) : Buffer.from([0, 0, n >> 7, n & 127, 0, 0]), body]);
  };
  const song = (version, frames, flags = 0) => {
    const tag = Buffer.concat([...frames, Buffer.alloc(20)]);
    return new Blob([Buffer.from([0x49, 0x44, 0x33, version, 0, flags, 0, 0, tag.length >> 7, tag.length & 127]), tag, 'audio']);
  };
  const picture = Buffer.concat([Buffer.from('\0image/jpeg\0\x03cover\0', 'latin1'), jpeg]);
  for (const version of [2, 3, 4]) {
    const names = version === 2 ? ['TT2', 'PIC'] : ['TIT2', 'APIC'];
    const cover = await usbCover(song(version, [frame(version, names[0], Buffer.alloc(200, 65)), frame(version, names[1], picture)]));
    assert.deepEqual(Buffer.from(await cover.arrayBuffer()), jpeg);
  }
  const broken = frame(3, 'APIC', picture);
  broken[5] = 255;
  for (const none of [new Blob(['']), new Blob(['no tag at all']), song(5, []), song(3, [frame(3, 'APIC', picture)], 0x80),
    song(3, [frame(3, 'TIT2', jpeg)]), song(3, [broken]), song(3, [frame(3, 'APIC', Buffer.from('text only'))])]) {
    assert.equal(await usbCover(none), undefined);
  }
});
