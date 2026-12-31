'use strict';

const { spawnSync } = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { createCoverageMap } = require('istanbul-lib-coverage');

const root = path.resolve(__dirname, '..');
const reports = fs.mkdtempSync(path.join(os.tmpdir(), 'ytu-coverage-'));
const goReport = path.join(reports, 'go.out');
const jsReport = path.join(reports, 'browser.json');
const minimum = 90;

function run(command, args, env = process.env) {
  const result = spawnSync(command, args, { cwd: root, env, stdio: 'inherit' });
  if (result.error) throw result.error;
  return result.status === 0;
}

function goStatements(report) {
  const blocks = new Map();
  for (const record of report.trim().split('\n').slice(1)) {
    const [position, statements, count] = record.split(" ");
    const hit = Number(count) > 0 || blocks.get(position)?.hit;
    blocks.set(position, { statements: Number(statements), hit });
  }
  let covered = 0;
  let total = 0;
  for (const block of blocks.values()) {
    total += block.statements;
    if (block.hit) covered += block.statements;
  }
  return { covered, total };
}

function check(label, { covered, total }) {
  const percentage = total ? covered * 100 / total : 0;
  console.log(label + ' statement coverage: ' + percentage.toFixed(2) + '% (' + covered + '/' + total + ')');
  if (percentage < minimum) console.error(label + ' requires at least ' + minimum + '% statement coverage.');
  return percentage >= minimum;
}

try {
  const { YTU_UI_GROUP, ...env } = process.env;
  const goTests = run('go', ['test', '-count=1', '-coverpkg=./...', '-coverprofile=' + goReport, './...']);
  const browserTests = run(process.execPath, ['--test', 'tests/ui.test.cjs'], { ...env, YTU_UI_COVERAGE: jsReport });
  const goCoverage = fs.existsSync(goReport) && check('Go', goStatements(fs.readFileSync(goReport, 'utf8')));
  const jsCoverage = fs.existsSync(jsReport) && check('JavaScript', createCoverageMap(JSON.parse(fs.readFileSync(jsReport, 'utf8'))).getCoverageSummary().statements);
  if (!goTests || !browserTests || !goCoverage || !jsCoverage) process.exitCode = 1;
} finally {
  fs.rmSync(reports, { recursive: true, force: true });
}
