import assert from 'node:assert/strict';
import test from 'node:test';

function label(value) {
  return value ?? 'untitled';
}

test('empty labels survive', () => {
  assert.equal(label(''), '');
});
