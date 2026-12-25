package main

import (
	"bytes"
	"os/exec"
	"testing"
)

// pageCheck runs the script of ui.html, read from stdin, against a stand-in
// document and stand-in replies, then works the Variables tab.
const pageCheck = `
const vm = require('vm');
const html = require('fs').readFileSync(0, 'utf8');
const script = html.split('<script>')[1].split('</script>')[0];

const element = () => ({
  value: '', textContent: '', className: '', children: [], dataset: {},
  append(...c) { this.children.push(...c); },
  replaceChildren(...c) { this.children = c; this.textContent = ''; },
  setAttribute() {}, focus() {}, reset() {},
});
const ids = {}, $ = id => ids[id] ??= element();
const list = [
  {name: 'A', dir: ''}, {name: 'A', dir: '/w/shop'}, {name: 'B', dir: '/w/blog'},
  {name: 'C', dir: ''}, {name: 'D', dir: '/w/end '},
];
const sent = [], asked = [], copied = [];
const context = {
  document: {getElementById: $, createElement: element, querySelectorAll: () => []},
  location: {hash: '#tok'}, window: {}, navigator: {clipboard: {writeText: async t => copied.push(t)}},
  scrollTo() {}, setTimeout, clearTimeout,
  confirm: text => { asked.push(text); return true; },
  fetch: async (url, o) => {
    sent.push([o.method, url, o.body].filter(Boolean).join(' '));
    const out = url === '/api/names' ? {vars: list, path: '/p'} :
      url.startsWith('/api/value') ? {value: 'v'} : {name: 'A', dir: '/w/shop'};
    return {ok: true, json: async () => out};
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

  await press(rows()[1], 'Delete');
  is('delete asks', asked.at(-1), 'Delete A in /w/shop?');
  is('delete sends', sent.at(-2), 'DELETE /api/var?name=A&dir=%2Fw%2Fshop');
  await press(rows()[0], 'Delete');
  is('delete of a shared one asks', asked.at(-1), 'Delete A?');
  is('delete of a shared one sends', sent.at(-2), 'DELETE /api/var?name=A&dir=');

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
