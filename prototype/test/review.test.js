// Logic checks for the Review prototype. Run: node prototype/test/review.test.js
//
// Each .dc.html file holds a component class in a <script data-dc-script> tag.
// This loads that class without a browser, drives its state and checks what it
// would show. It does not render anything, so it says nothing about layout.

const fs = require('fs');
const path = require('path');
const dir = path.join(__dirname, '..', 'canvas');

global.DCLogic = class {
  constructor(props) { this.props = props || {}; }
  setState(next) { this.state = { ...this.state, ...next }; }
};

function load(file, narrow) {
  const source = fs.readFileSync(path.join(dir, file), 'utf8');
  const code = source.match(/data-dc-script[^>]*>([\s\S]*?)<\/script>/)[1];
  // A narrow screen is one where the 760px media query matches.
  global.window = narrow
    ? { matchMedia: () => ({ matches: true, addEventListener() {}, removeEventListener() {} }) }
    : undefined;
  const Component = eval('(function(){' + code + ';return Component})()');
  return new Component({});
}

let failed = 0;
function eq(actual, expected, name) {
  const ok = JSON.stringify(actual) === JSON.stringify(expected);
  if (!ok) failed += 1;
  console.log(ok ? 'ok  ' : 'FAIL', name, ok ? '' : JSON.stringify(actual));
}
const type = (value) => ({ target: { value } });

// Desktop: the waiting queue
let c = load('Review.dc.html');
let v = c.renderVals();
eq([v.needsCount, v.queue.length, v.d.heading.slice(0, 7), v.sections.map((s) => s.count)],
  ['3', 3, 'planner', [4, 5, 6, 14, 37]], 'starts with three waiting and the right section counts');

v.d.startReject();
c.renderVals().d.reject();
eq(c.renderVals().d.hasErr, true, 'rejecting with an empty note is refused');

c.renderVals().d.typeNote(type('Wait for the keys.'));
c.renderVals().d.reject();
v = c.renderVals();
eq([v.d.result, v.needsCount, v.d.lines.length, v.d.nextLabel],
  ['Rejected.', '2', 4, 'Next: builder-1\u2019s new issue'], 'rejecting with a note leaves the issue unchanged');

v.d.goNext();
c.renderVals().d.approve();
v = c.renderVals();
eq([v.d.told, v.sections[3].count, v.d.lines[0].anim],
  ['CHK-156 is in Backlog, and builder-1 has been told.', 15, 'land 900ms ease-out'],
  'approving a new issue adds it to Backlog');

v.d.goNext();
c.renderVals().d.sendAnswer();
eq(c.renderVals().d.err, 'Write an answer first.', 'an empty answer is refused');

c.renderVals().d.typeAnswer(type('No, staff only.'));
c.renderVals().d.sendAnswer();
v = c.renderVals();
eq([v.needsTitle, v.clear, v.d.hasNext], ['Nothing needs you', true, false], 'the queue clears');

// Desktop: an issue
c.setState({ sel: 'CHK-146' });
v = c.renderVals();
eq([v.d.canTake, v.d.crit.length, v.d.hist.length], [true, 3, 4], 'the issue page shows criteria and history');

v.d.take();
v = c.renderVals();
eq([v.d.canTake, v.d.lines[0].value, v.sections[2].count, v.d.hist[0].who],
  [false, 'Ready', 7, 'You took it back'], 'taking work back returns the issue to Ready');

c.setState({ q: 'refund' });
eq(c.renderVals().sections.map((s) => s.n), [1, 0, 0, 0, 0], 'find filters every section');

c.setState({ q: 'apple' });
eq(c.renderVals().sections[3].open, true, 'find opens folded sections');

c = load('Review.dc.html');
c.renderVals().d.approve();
c.setState({ sel: 'CHK-151' });
v = c.renderVals();
eq([v.d.lines[2].value, v.sections[2].rows[0].prio, v.sections[2].rows[0].ask],
  ['Urgent', 'Urgent', false], 'an approval reaches the row and the issue page');

// Phone
c = load('Review-Phone.dc.html', true);
v = c.renderVals();
eq([v.showList, v.showDetail, v.back], [true, false, false], 'the phone starts on the list');

v.queue[0].pick();
v = c.renderVals();
eq([v.showList, v.showDetail, v.back], [false, true, true], 'the phone opens a change');

v.d.approve();
c.renderVals().goList();
eq(c.renderVals().showList, true, 'the phone goes back to the list');

c = load('Review-Phone-Change.dc.html', true);
eq(c.renderVals().d.action, 'Raise to Urgent', 'the phone change screen starts open');

c = load('Review-Issue.dc.html');
eq(c.renderVals().d.heading, 'Split the payment form into steps', 'the issue screen starts on CHK-146');

console.log(failed ? `\n${failed} failed` : '\nall passed');
process.exit(failed ? 1 : 0);
