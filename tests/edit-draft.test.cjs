const assert = require('node:assert/strict');
const test = require('node:test');

test('reload keeps changed fields without resubmitting untouched values', async () => {
  const {bookmarkChanges} = await import('../cmd/whiskers-desktop/web/static/edit-draft.mjs');
  const base = {title: 'Original title', url: 'https://docs.example/a', description: 'Original description', notes: 'Original notes', tags: ['a', 'b']};
  const draft = {...base, title: 'Draft title', notes: '', tags: ['b', 'a']};
  const latest = {...base, title: 'External title', description: 'External description', tags: ['c']};
  const rebased = {...latest, ...bookmarkChanges(base, draft)};
  assert.deepEqual(rebased, {...latest, title: 'Draft title', notes: ''});
  assert.deepEqual(bookmarkChanges(latest, rebased), {title: 'Draft title', notes: ''});
  assert.deepEqual(bookmarkChanges(latest, {...rebased, title: latest.title}), {notes: ''});
  assert.deepEqual(bookmarkChanges(latest, {...latest, tags: []}), {tags: []});
  assert.deepEqual(bookmarkChanges(latest, latest), {});
});
