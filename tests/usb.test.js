'use strict';

const { test } = require('node:test');
const assert = require('node:assert/strict');
const { copyMissingUSBFile } = require('../static/usb.js');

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
