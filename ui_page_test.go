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
  attrs: {}, setAttribute(k, v) { this.attrs = {...this.attrs, [k]: v}; }, focus() {}, reset() {}, showModal() { this.open = true; }, close() { this.open = false; },
});
// A select keeps only a value it offers, as a browser's does.
const select = () => {
  const e = element();
  let chosen = '';
  Object.defineProperty(e, 'value', {get: () => chosen, set: v => chosen = e.children.some(o => o.value === v) ? v : ''});
  e.replaceChildren = (...c) => { e.children = c; chosen = c[0]?.value ?? ''; };
  return e;
};
const ids = {use: select(), vprofile: select(), cprofile: select()}, $ = id => ids[id] ??= element();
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
let state = {names: [], here: 'default', tie: ''}; // the profiles, as pai gives them
let refuse = ''; // when set, switching the profile is refused with it
let kept = [{id: 'qr', title: 'QR code'}, {id: 'json', title: 'JSON'}]; // the favourites
let unreachable = ''; // when set, the list of tools cannot be fetched
let unsaved = ''; // when set, saving the favourites is refused with it
const site = [
  {id: 'json', title: 'JSON', description: 'Format and check'},
  {id: 'qr', title: 'QR code', description: 'Make a code from a link'},
  {id: 'base64', title: 'Base64', description: ''},
  {id: '../up', title: 'Bad', description: ''},
];
const frames = []; // every frame the page made
const create = tag => {
  const e = element();
  if (tag === 'iframe') frames.push(e);
  return e;
};
const context = {
  document: {getElementById: $, createElement: create, querySelectorAll: () => []},
  location: {hash: '#tok'}, window: {}, navigator: {clipboard: {writeText: async t => copied.push(t)}},
  scrollTo() {}, setTimeout, clearTimeout, URL,
  confirm: text => { asked.push(text); return true; },
  fetch: async (url, o) => {
    sent.push([o.method, url, o.body].filter(Boolean).join(' '));
    const given = o.body ? JSON.parse(o.body) : {};
    const full = url === '/api/tools' && o.method === 'PUT' && unsaved;
    if (url === '/api/tools' && o.method === 'PUT' && !full) kept = given.favourites;
    const out = full ? {error: unsaved} : url === '/api/tools' ? {favourites: kept} :
      url === '/api/tools/list' ? (unreachable ? {error: unreachable} : {tools: site, note: ''}) :
      url === '/api/names' ? {vars: list, path: '/p', profiles: state} :
      url === '/api/commands' ? {commands: saved, here: '/h', profiles: state} :
      url.startsWith('/api/value') ? {value: 'v'} :
      url.startsWith('/api/folders') ? listing(url) :
      url === '/api/profile' && refuse ? {error: refuse} :
      {name: 'A', dir: given.dir ? '/w/shop' : '', profile: given.profile};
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

  // With no profiles made, nothing about them shows.
  is('no profile bar, no choice', [$('profile').hidden, $('vprofile').hidden, $('cprofile').hidden].join(), 'true,true,true');
  const lastLine = row => text(row.children[1].children.at(-1));
  is('an action has no label', lastLine($('clist').children[0]), 'in /h');

  const choices = id => $(id).children.map(o => o.value + '=' + o.textContent).join();
  state = {names: ['home', 'work'], here: 'work', tie: ''};
  list.splice(0, list.length, {name: 'A', dir: ''}, {name: 'A', dir: '', profile: 'home'}, {name: 'A', dir: '', profile: 'work'});
  saved.push({name: 'web', command: 'npm run work', dir: '', profile: 'work', params: [], status: ''});
  $('folder').value = '';
  await context.load();
  is('the bar shows the profile in effect', [$('profile').hidden, $('use').value, $('use').disabled, $('tie').textContent].join(), 'false,work,false,');
  is('its choices', choices('use'), 'default=default,home=home,work=work');
  is('the add forms offer shared first', choices('vprofile'), '=Shared,home=Profile: home,work=Profile: work');
  is('for actions too', choices('cprofile'), choices('vprofile'));
  is('shared is the default', [$('vprofile').value, $('cprofile').value, $('vprofile').hidden, $('cprofile').hidden].join(), ',,false,false');
  is('variables are labelled', rows().map(title).join('|'), 'A|A in profile home|A in profile work');

  $('filter').value = 'home';
  $('filter').oninput();
  is('the filter finds by profile', rows().length, 1);
  $('filter').value = '';
  $('filter').oninput();

  await press(rows()[2], 'Show');
  is('show of a profile one', sent.at(-1), 'GET /api/value?name=A&dir=&profile=work');
  await press(rows()[1], 'Copy');
  is('copy of a profile one', [sent.at(-1), $('msg').textContent].join(), 'GET /api/value?name=A&dir=&profile=home,Copied A in profile home');
  await press(rows()[2], 'Delete');
  is('delete of a profile one asks', asked.at(-1), 'Delete A in profile work?');
  is('delete of a profile one sends', sent.at(-2), 'DELETE /api/var?name=A&dir=&profile=work');

  await press(rows()[1], 'Edit');
  is('edit picks its profile', [$('name').value, $('vprofile').value, $('folder').value, $('save').textContent].join(), 'A,home,,Update');
  is('a profile closes the folder', [$('folder').disabled, $('choose').disabled, $('vprofile').disabled].join(), 'true,true,false');
  $('name').value = 'NEW';
  $('name').oninput();
  is('a new name in a profile is added', $('save').textContent, 'Add');
  await $('form').onsubmit({preventDefault() {}});
  is('save to a profile sends', sent.at(-2), 'PUT /api/var {"name":"NEW","dir":"","value":"v","profile":"home"}');
  is('no Keel hint for a profile', $('msg').textContent, 'Saved A in profile home');
  $('vprofile').value = '';
  $('folder').value = '/w/shop';
  $('folder').oninput();
  is('a folder closes the profile choice', [$('folder').disabled, $('vprofile').disabled].join(), 'false,true');
  $('folder').value = '';
  $('folder').oninput();
  is('and both open again', [$('folder').disabled, $('vprofile').disabled].join(), 'false,false');

  $('use').value = 'default';
  state = {...state, here: 'default'};
  await $('use').onchange();
  is('switching does what pai use does', sent.find(s => s.startsWith('PUT /api/profile ')), 'PUT /api/profile {"name":"default"}');
  is('and says so', [$('use').value, $('msg').textContent].join(), 'default,Using default');
  refuse = 'there is no profile "home"';
  $('use').value = 'home';
  await $('use').onchange();
  is('a refused switch goes back', [$('use').value, $('msg').textContent].join(), 'default,' + refuse);
  refuse = '';

  state = {names: ['home', 'work'], here: 'work', tie: '/w/shop'};
  await context.actions();
  is('a tie disables the selector', [$('use').value, $('use').disabled].join(), 'work,true');
  is('and names the folder', $('tie').textContent, 'The folder /w/shop is tied to work, so it cannot be switched here.');

  const acts = () => $('clist').children;
  is('actions are labelled', acts().map(lastLine).join('|'), 'shared  \u00b7  in /h|profile work  \u00b7  in /h');
  const own = acts()[1], actionButton = label => own.children[2].children.find(b => b.textContent === label);
  await click(own.children[0]);
  is('run names the profile', sent.at(-2), 'POST /api/command/run?name=web&profile=work {}');
  await click(actionButton('Edit'));
  is('edit picks the action\'s profile', $('cprofile').value, 'work');
  await $('cform').onsubmit({preventDefault() {}});
  is('save keeps it there', sent.filter(s => s.startsWith('PUT /api/command ')).at(-1),
    'PUT /api/command {"name":"web","command":"npm run work","dir":"","description":"","profile":"work"}');
  is('and says where', $('msg').textContent, 'Saved web of profile work');
  await click(actionButton('Delete'));
  is('delete asks, naming the profile', asked.at(-1), 'Delete the action web of profile work?');
  is('delete names the profile', sent.at(-2), 'DELETE /api/command?name=web&profile=work');
  saved[1].running = true;
  await context.actions();
  await click(acts()[1].children[0]);
  is('stop names the profile', sent.at(-2), 'POST /api/command/stop?name=web&profile=work');
  saved[1].running = false;
  await click($('cnew'));
  is('a new action is shared', $('cprofile').value, '');

  // One still running after its profile was removed elsewhere keeps its profile
  // in the form, so that saving it cannot write over the shared one.
  state = {names: ['home'], here: 'default', tie: ''};
  saved[1].running = true;
  await context.actions();
  await click(acts()[1].children[2].children.find(b => b.textContent === 'Edit'));
  is('editing one of a removed profile', [$('cprofile').value, $('cprofile').hidden].join(), 'work,false');
  await $('cform').onsubmit({preventDefault() {}});
  is('saving it still names the profile', sent.filter(s => s.startsWith('PUT /api/command ')).at(-1).includes('"profile":"work"'), true);
  await click($('cnew'));
  is('a new action does not offer it again', choices('cprofile'), '=Shared,home=Profile: home');
  saved[1].running = false;
  state = {names: ['home', 'work'], here: 'work', tie: ''};
  await context.load();

  // A chosen profile that has gone is not swapped for shared behind the owner's back.
  $('vprofile').value = 'home';
  state = {names: [], here: 'default', tie: ''};
  await context.load();
  is('the gone choice stays', [$('vprofile').value, $('vprofile').hidden, $('cprofile').hidden, $('profile').hidden].join(), 'home,false,true,true');

  // The Tools tab. Before the button, the favourites come from this computer only.
  const favRows = () => $('tfavs').children;
  const found = () => $('tall').children;
  const act = (row, label) => row.children[1].children.find(b => b.textContent === label);
  const names = rows => rows.map(r => r.children[0].children[0].textContent).join();
  const contacts = () => sent.filter(s => s === 'GET /api/tools/list').length;
  context.show('tools');
  await settle();
  is('favourites before the button', names(favRows()), 'QR code,JSON');
  is('nothing is fetched', contacts(), 0);
  is('use is closed', act(favRows()[0], 'Use').disabled, true);
  await click(act(favRows()[0], 'Use'));
  is('and makes no frame', frames.length, 0);
  is('no search yet', $('tsearch').hidden, true);

  unreachable = 'cannot get the tools from tools.eknath.dev: no route';
  await click($('tgo'));
  is('a site out of reach is said', $('ttext').textContent, unreachable);
  is('favourites stay', names(favRows()), 'QR code,JSON');
  is('it can be tried again', [$('tgo').textContent, $('tgo').disabled, $('tsearch').hidden].join(), 'Try contacting tools.eknath.dev again,false,true');
  unreachable = '';
  await click($('tgo'));
  is('the button goes away', [$('tgate').hidden, $('tsearch').hidden].join(), 'true,false');
  is('all tools', names(found()), 'JSON,QR code,Base64,Bad');
  for (const [typed, want] of [
    ['base', 'Base64'], ['QR', 'QR code'], ['from a link', 'QR code'], ['check format', 'JSON'], [' json ', 'JSON'],
  ]) {
    $('tfilter').value = typed;
    $('tfilter').oninput();
    is('search ' + typed, names(found()), want);
  }
  $('tfilter').value = 'zzz';
  $('tfilter').oninput();
  is('no tool', $('tall').textContent, 'No tool matches.');
  $('tfilter').value = '';
  $('tfilter').oninput();
  is('a favourite cannot be added twice', act(found()[0], 'Added').disabled, true);

  await click(act(found()[2], 'Add'));
  is('add saves id and title only', sent.at(-1),
    'PUT /api/tools {"favourites":[{"id":"qr","title":"QR code"},{"id":"json","title":"JSON"},{"id":"base64","title":"Base64"}]}');
  is('ends cannot go further', [act(favRows()[0], '\u2191').disabled, act(favRows()[2], '\u2193').disabled].join(), 'true,true');
  await click(act(favRows()[2], '\u2191'));
  is('up', names(favRows()), 'QR code,Base64,JSON');
  await click(act(favRows()[0], '\u2193'));
  is('down', names(favRows()), 'Base64,QR code,JSON');
  await click(act(favRows()[1], 'Remove'));
  is('remove asks', asked.at(-1), 'Remove QR code from your favourites?');
  is('remove', names(favRows()), 'Base64,JSON');
  unsaved = 'tools.json: broken';
  await click(act(favRows()[1], '\u2191'));
  is('a refused save is said', $('msg').textContent, unsaved);
  is('and the order stays', names(favRows()), 'Base64,JSON');
  unsaved = '';
  await click(act(favRows()[1], '\u2191'));
  is('the next save still goes', names(favRows()), 'JSON,Base64');
  await click(act(favRows()[1], '\u2191'));

  is('no frame until one is used', frames.length, 0);
  await click(act(favRows()[1], 'Use'));
  is('the edit view', frames[0].src, 'https://tools.eknath.dev/json/play/#mode=edit');
  is('sandboxed', frames[0].attrs.sandbox, 'allow-scripts allow-same-origin allow-downloads allow-modals allow-popups allow-popups-to-escape-sandbox');
  is('may copy', frames[0].attrs.allow, 'clipboard-write');
  is('it shows in place of the lists', [$('tframe').children.length, $('tview').hidden, $('tlists').hidden].join(), '1,false,true');
  await click($('tback'));
  is('back drops the frame', [$('tframe').children.length, $('tview').hidden, $('tlists').hidden].join(), '0,true,false');
  await click(act(found()[3], 'Use'));
  is('a bad id is never framed', frames.length, 1);

  const before = contacts();
  context.show('tools');
  await settle();
  is('asked once per page load', [contacts() - before, $('tgate').hidden].join(), '0,true');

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
