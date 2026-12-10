#!/usr/bin/env node
'use strict';

// Starts the skillbook program that npm installed for this system. The program itself is a
// single native binary; it comes from one of this package's optional dependencies (one per
// system, named <this package>-<platform>-<arch>), and npm installs only the one that fits.
// Nothing is downloaded here and no install script runs.

const { spawnSync } = require('child_process');
const fs = require('fs');
const pkg = require('../package.json');

const REPO = 'https://github.com/osrbck/skillbook';

function fail(lines) {
  process.stderr.write(['skillbook: ' + lines[0]].concat(lines.slice(1)).join('\n') + '\n');
  process.exit(1);
}

function otherWays() {
  return [
    'Install without npm instead:',
    process.platform === 'win32'
      ? '  irm https://raw.githubusercontent.com/osrbck/skillbook/main/install.ps1 | iex'
      : '  curl -fsSL https://raw.githubusercontent.com/osrbck/skillbook/main/install.sh | sh',
    'or download a build from ' + REPO + '/releases',
  ];
}

function find() {
  const target = process.platform + '-' + process.arch;
  const name = pkg.name + '-' + target;
  const file = process.platform === 'win32' ? 'skillbook.exe' : 'skillbook';
  try {
    return require.resolve(name + '/bin/' + file);
  } catch (err) {
    if (!(pkg.optionalDependencies || {})[name]) {
      fail(['there is no build for ' + target + '.'].concat(otherWays()));
    }
    fail([
      'the build for ' + target + ' (' + name + ') is not installed.',
      'npm leaves it out when it could not download it at install time, or when optional',
      'dependencies are turned off (--omit=optional, --no-optional). Install from scratch:',
      '  npm uninstall -g ' + pkg.name + ' && npm install -g ' + pkg.name,
      'With npx, run it with a clean cache:  npx --yes --prefer-online ' + pkg.name + '@latest install',
      '',
    ].concat(otherWays()));
  }
}

const binary = find();

if (process.platform !== 'win32') {
  // some ways of unpacking a package lose the executable bit
  try {
    fs.accessSync(binary, fs.constants.X_OK);
  } catch (err) {
    try {
      fs.chmodSync(binary, 0o755);
    } catch (ignored) {
      // the run below reports it
    }
  }
}

const result = spawnSync(binary, process.argv.slice(2), { stdio: 'inherit', windowsHide: true });

if (result.error) {
  fail(['could not start ' + binary + ': ' + result.error.message]);
}
if (result.signal) {
  process.kill(process.pid, result.signal);
}
process.exit(result.status === null ? 1 : result.status);
