package main

import (
	"bytes"
	"os/exec"
	"testing"
)

// pageCheck runs the script of ui.html, read from stdin, against a stand-in
// document and stand-in replies, then works the Variables tab and the folder picker.
const pageCheck = `
const vm = require('vm');
const html = require('fs').readFileSync(0, 'utf8');
const script = html.split('<script>')[1].split('</script>')[0];

const element = () => ({
  value: '', textContent: '', className: '', children: [], dataset: {},
  append(...c) { this.children.push(...c); },
  replaceChildren(...c) { this.children = c; this.textContent = ''; },
  setAttribute() {}, focus() {}, reset() {}, showModal() { this.open = true; }, close() { this.open = false; },
});
const ids = {}, $ = id => ids[id] ??= element();
const list = [
  {name: 'A', dir: ''}, {name: 'A', dir: '/w/shop'}, {name: 'B', dir: '/w/blog'},
  {name: 'C', dir: ''}, {name: 'D', dir: '/w/end '},
];
const sent = [], asked = [], copied = [];
const saved = [{name: 'web', command: 'npm run dev', dir: '', description: 'Start the shop', params: [], status: ''}];
// The folders the picker finds: each one's, and with hidden=1 ".git" too.
const tree = {'/': ['home'], '/home': ['me'], '/home/me': ['notes', 'shop'], '/home/me/shop': [], '/w/shop': ['api']};
const listing = url => {
  const q = new URL(url, 'http://x').searchParams, path = q.get('path') || '/home/me';
  if (!tree[path]) return {error: 'cannot open ' + path};
  const names = q.get('hidden') === '1' ? ['.git', ...tree[path]] : tree[path];
  return {path, parent: path === '/' ? '' : path.replace(/\/[^/]*$/, '') || '/', folders: names, used: ['/w/shop']};
};
let hold; // when set, the next folder reply waits for it
const context = {
  document: {getElementById: $, createElement: element, querySelectorAll: () => []},
  location: {hash: '#tok'}, window: {}, navigator: {clipboard: {writeText: async t => copied.push(t)}},
  scrollTo() {}, setTimeout, clearTimeout, URL,
  confirm: text => { asked.push(text); return true; },
  fetch: async (url, o) => {
    sent.push([o.method, url, o.body].filter(Boolean).join(' '));
    const out = url === '/api/names' ? {vars: list, path: '/p'} :
      url === '/api/commands' ? {commands: saved, here: '/h'} :
      url.startsWith('/api/value') ? {value: 'v'} :
      url.startsWith('/api/folders') ? listing(url) :
      {name: 'A', dir: o.body && JSON.parse(o.body).dir ? '/w/shop' : ''};
    if (url.startsWith('/api/folders') && hold) { const wait = hold; hold = null; await wait; }
    return {ok: !out.error, json: async () => out};
  },
};

let failed = false;
function is(what, got, want) {
  if (got !== want) { failed = true; console.log(what + ': got ' + JSON.stringify(got) + ', want ' + JSON.stringify(want)); }
}
const settle = () => new Promise(done => setImmediate(done));
const text = e => typeof e === 'string' ? e : e.textContent + e.children.map(text).join('');
const rows = () => $('list').children;
const title = row => text(row.children[0].children[0]);
const press = async (row, label) => {
  const b = row.children[1].children.find(b => b.textContent === label);
  await b.onclick();
  await settle();
};

(async () => {
  vm.runInNewContext(script, context);
  await settle();

  is('titles', rows().map(title).join('|'), 'A|A in /w/shop|B in /w/blog|C|D in /w/end ');
  is('a shared row has the name alone', rows()[0].children[0].children[0].children.length, 0);

  for (const [name, dir, want] of [
    ['A', '', 'Update'], ['A', '/w/shop', 'Update'], ['env:A', ' /w/shop/ ', 'Update'], [' A ', '/w/shop', 'Update'],
    ['A', '   ', 'Update'], ['D', '/w/end ', 'Update'],
    ['A', '/w/blog', 'Add'], ['A', '/w/sho', 'Add'], ['A', '/w/shop/sub', 'Add'], ['A', '/w', 'Add'],
    ['a', '/w/shop', 'Add'], ['B', '', 'Add'], ['C', '/w/shop', 'Add'], ['', '/w/shop', 'Add'], ['', '', 'Add'],
  ]) {
    for (const typedIn of ['name', 'folder']) { // either field brings the button up to date
      $('name').value = name;
      $('folder').value = dir;
      $('save').textContent = '?';
      $(typedIn).oninput();
      is('button for ' + JSON.stringify([name, dir]), $('save').textContent, want);
    }
  }

  for (const [typed, want] of [
    ['', 5], ['a', 2], ['shop', 1], ['SHOP', 1], ['/w/', 3], ['w/blog', 1], ['env:A', 2], [' blog ', 1],
  ]) {
    $('filter').value = typed;
    $('filter').oninput();
    is('rows for filter ' + JSON.stringify(typed), rows().length, want);
  }
  $('filter').value = 'x'.repeat(5000);
  $('filter').oninput();
  is('no match', $('list').textContent, 'No variable matches.');
  $('filter').value = '';
  $('filter').oninput();

  const shownValue = row => row.children[0].children[1].textContent;
  await press(rows()[1], 'Show');
  is('show asks for', sent.at(-1), 'GET /api/value?name=A&dir=%2Fw%2Fshop');
  is('show puts the value in its row only', rows().map(shownValue).join(), '••••••••,v,••••••••,••••••••,••••••••');
  await press(rows()[1], 'Hide');
  is('hide', shownValue(rows()[1]), '••••••••');
  await press(rows()[2], 'Copy');
  is('copy asks for', sent.at(-1), 'GET /api/value?name=B&dir=%2Fw%2Fblog');
  is('copy', copied.join(), 'v');
  is('copy says', $('msg').textContent, 'Copied B in /w/blog');

  await press(rows()[1], 'Edit');
  is('edit fills', [$('name').value, $('folder').value, $('value').value, $('save').textContent].join(), 'A,/w/shop,v,Update');
  is('edit asks for', sent.at(-1), 'GET /api/value?name=A&dir=%2Fw%2Fshop');
  await press(rows()[0], 'Edit');
  is('edit of a shared one empties the folder', $('folder').value, '');

  $('name').value = 'A';
  $('folder').value = ' /w/shop// ';
  await $('form').onsubmit({preventDefault() {}});
  is('save sends', sent.at(-2), 'PUT /api/var {"name":"A","dir":"/w/shop","value":"v"}');
  is('no Keel hint for a folder', $('msg').textContent, 'Saved A in /w/shop');
  $('folder').value = '';
  await $('form').onsubmit({preventDefault() {}});
  is('the Keel hint for a shared one', $('msg').textContent, 'Saved A. In Keel, name it env:A');

  await press(rows()[1], 'Delete');
  is('delete asks', asked.at(-1), 'Delete A in /w/shop?');
  is('delete sends', sent.at(-2), 'DELETE /api/var?name=A&dir=%2Fw%2Fshop');
  await press(rows()[0], 'Delete');
  is('delete of a shared one asks', asked.at(-1), 'Delete A?');
  is('delete of a shared one sends', sent.at(-2), 'DELETE /api/var?name=A&dir=');

  // The folder picker.
  const shownFolders = () => $('flist').children.map(text).join();
  const click = async b => { await b.onclick(); await settle(); };
  const into = name => click($('flist').children.find(b => b.textContent === name));
  const asksFor = () => sent.at(-1).replace('GET /api/folders?', '');

  $('name').value = 'A';
  $('folder').value = '';
  await click($('choose'));
  is('it opens', $('fdialog').open, true);
  is('with nothing typed it asks for home', asksFor(), 'path=');
  is('home', [$('fpath').textContent, shownFolders()].join(' '), '/home/me notes,shop');
  is('used folders on top', $('fused').children.map(text).join(), 'Used in pai,/w/shop');
  await into('shop');
  is('into', $('fpath').textContent, '/home/me/shop');
  is('an empty folder says so', $('flist').textContent, 'No folders in here.');
  await click($('fup'));
  is('up', $('fpath').textContent, '/home/me');
  await into('notes');
  is('one that cannot be opened keeps the list', [$('fpath').textContent, shownFolders()].join(' '), '/home/me notes,shop');
  is('and says why', $('ferr').textContent, 'cannot open /home/me/notes');
  $('fhidden').checked = true;
  $('fhidden').onchange();
  await settle();
  is('hidden folders are asked for', asksFor(), 'path=%2Fhome%2Fme&hidden=1');
  is('and shown, with the old error gone', shownFolders() + $('ferr').textContent, '.git,notes,shop');
  $('fhidden').checked = false;
  await click($('fup'));
  await click($('fup'));
  is('nothing above the root', [$('fpath').textContent, $('fup').disabled].join(), '/,true');
  await into('home');
  is('no doubled slash', $('fpath').textContent, '/home');
  await click($('fused').children[1]);
  is('a used folder opens', $('fpath').textContent, '/w/shop');
  await click($('fuse'));
  is('use fills the field', [$('folder').value, $('save').textContent, $('fdialog').open].join(), '/w/shop,Update,false');

  $('folder').value = ' /w/shop/ ';
  await click($('choose'));
  is('it starts at the folder typed', asksFor(), 'path=%2Fw%2Fshop');
  await click($('fcancel'));
  is('cancel leaves the field', $('folder').value, ' /w/shop/ ');

  $('folder').value = 'nope';
  await click($('choose'));
  is('a folder that cannot be listed gives home', [$('fpath').textContent, $('ferr').textContent].join(), '/home/me,cannot open nope');

  $('cdir').value = '';
  await click($('cchoose'));
  await into('shop');
  await click($('fuse'));
  is('the action form is filled', [$('cdir').value, $('folder').value].join(), '/home/me/shop,nope');

  // A slow reply that arrives after a newer one is dropped.
  $('cdir').value = '';
  await click($('cchoose'));
  let release;
  hold = new Promise(done => release = done);
  const slow = $('flist').children.find(b => b.textContent === 'shop').onclick();
  await click($('fup'));
  release();
  await slow;
  await settle();
  is('the newest request wins', $('fpath').textContent, '/home');
  await click($('fcancel'));

  // An action's description is listed, and editing the action keeps it.
  await context.actions();
  const action = $('clist').children[0];
  is('the description is listed', text(action.children[1]).startsWith('Start the shop'), true);
  await click(action.children[2].children.find(b => b.textContent === 'Edit'));
  is('edit fills the description', $('cdesc').value, 'Start the shop');
  $('cline').value = 'npm start';
  await $('cform').onsubmit({preventDefault() {}});
  is('save sends it', sent.find(s => s.startsWith('PUT /api/command ')),
    'PUT /api/command {"name":"web","command":"npm start","dir":"","description":"Start the shop"}');
  await click($('cnew'));
  is('a new action starts without one', $('cdesc').value, '');

  process.exit(failed ? 1 : 0);
})().catch(e => { console.log(e.stack); process.exit(1); });
`

func TestThePagesScript(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed, so the page's script is not run")
	}
	cmd := exec.Command(node, "-e", pageCheck)
	cmd.Stdin = bytes.NewReader(page)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
