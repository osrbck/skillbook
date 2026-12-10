#!/usr/bin/env node
// Turns the release binaries into npm packages, ready for `npm publish`.
//
//   node scripts/npm-build.mjs --version v0.3.0 [--dist dist] [--out dist/npm]
//
// Reads  <dist>/skillbook-<os>-<arch>[.exe]   (what the release workflow builds)
// Writes <out>/skillbook-<platform>-<arch>/   one package per system, holding its binary
//        <out>/skillbook/                     the package people install: a launcher that
//                                             depends on the six above as optional dependencies
//
// The package name is taken from npm/package.json, so that file is the only place to change
// it. Publish the system packages first and the main one last (the release workflow does).
// No dependencies: Node's standard library only.

import { chmodSync, cpSync, existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');

// Go's names for a system → npm's (process.platform, process.arch).
const TARGETS = [
  { os: 'linux', arch: 'amd64', platform: 'linux', cpu: 'x64' },
  { os: 'linux', arch: 'arm64', platform: 'linux', cpu: 'arm64' },
  { os: 'darwin', arch: 'amd64', platform: 'darwin', cpu: 'x64' },
  { os: 'darwin', arch: 'arm64', platform: 'darwin', cpu: 'arm64' },
  { os: 'windows', arch: 'amd64', platform: 'win32', cpu: 'x64' },
  { os: 'windows', arch: 'arm64', platform: 'win32', cpu: 'arm64' },
];

function fail(message) {
  console.error(`npm-build: ${message}`);
  process.exit(1);
}

function options(argv) {
  const found = { dist: 'dist', out: join('dist', 'npm') };
  for (let i = 0; i < argv.length; i += 2) {
    const name = argv[i].replace(/^--/, '');
    if (!['version', 'dist', 'out'].includes(name) || argv[i + 1] === undefined) {
      fail('usage: npm-build.mjs --version v1.2.3 [--dist dist] [--out dist/npm]');
    }
    found[name] = argv[i + 1];
  }
  if (!found.version) fail('--version is required, like v1.2.3');
  const version = found.version.replace(/^v/, '');
  if (!/^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$/.test(version)) {
    fail(`the version must look like v1.2.3, got: ${found.version}`);
  }
  return { version, dist: resolve(root, found.dist), out: resolve(root, found.out) };
}

function writeJSON(file, value) {
  writeFileSync(file, JSON.stringify(value, null, 2) + '\n');
}

// A plain file that everybody may read, whatever its mode is in the working copy.
function copyText(from, to) {
  writeFileSync(to, readFileSync(from), { mode: 0o644 });
}

const { version, dist, out } = options(process.argv.slice(2));
const main = JSON.parse(readFileSync(join(root, 'npm', 'package.json'), 'utf8'));
const shared = Object.fromEntries(
  ['homepage', 'bugs', 'repository', 'license', 'publishConfig'].map((key) => [key, main[key]]),
);
const short = main.name.split('/').pop(); // "@scope/skillbook" → "skillbook"

rmSync(out, { recursive: true, force: true });
const optional = {};

for (const target of TARGETS) {
  const exe = target.os === 'windows' ? '.exe' : '';
  const binary = join(dist, `skillbook-${target.os}-${target.arch}${exe}`);
  if (!existsSync(binary)) fail(`missing ${binary}: build the release binaries first`);

  const name = `${main.name}-${target.platform}-${target.cpu}`;
  const dir = join(out, `${short}-${target.platform}-${target.cpu}`);
  mkdirSync(join(dir, 'bin'), { recursive: true });
  cpSync(binary, join(dir, 'bin', `skillbook${exe}`));
  chmodSync(join(dir, 'bin', `skillbook${exe}`), 0o755);
  copyText(join(root, 'LICENSE'), join(dir, 'LICENSE'));
  writeFileSync(
    join(dir, 'README.md'),
    `# ${name}\n\nThe skillbook program for ${target.platform} ${target.cpu}. ` +
      `It is installed for you as a part of [${main.name}](https://www.npmjs.com/package/${main.name}); ` +
      `install that package, not this one.\n`,
  );
  writeJSON(join(dir, 'package.json'), {
    name,
    version,
    description: `The skillbook program for ${target.platform} ${target.cpu}; a part of ${main.name}.`,
    ...shared,
    os: [target.platform],
    cpu: [target.cpu],
    files: ['bin', 'README.md', 'LICENSE'],
  });
  optional[name] = version;
}

const dir = join(out, short);
mkdirSync(join(dir, 'bin'), { recursive: true });
cpSync(join(root, 'npm', 'bin', 'skillbook.js'), join(dir, 'bin', 'skillbook.js'));
chmodSync(join(dir, 'bin', 'skillbook.js'), 0o755);
copyText(join(root, 'npm', 'README.md'), join(dir, 'README.md'));
copyText(join(root, 'LICENSE'), join(dir, 'LICENSE'));
writeJSON(join(dir, 'package.json'), { ...main, version, optionalDependencies: optional });

console.log(`${main.name} ${version}: ${TARGETS.length + 1} packages in ${out}`);
