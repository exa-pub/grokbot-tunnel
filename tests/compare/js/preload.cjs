// Loaded into the desktop's daemon with --require when a scenario asks for a
// patch of the bundle. A patch replaces one piece of the daemon's source as it
// is compiled; the piece is found by a text that survives minification and
// must occur exactly once in the daemon's files, so a release that changes it
// fails loudly instead of running unpatched. Since 1.14 the daemon is several
// files, of which main.cjs loads the others when it needs them.
//
//   GROKBOT_COMPARE_PATCHES=ripgrep,...
'use strict';
const fs = require('node:fs');
const Module = require('node:module');
const path = require('node:path');

const patches = {
  // The released daemon never sets its ripgrep path, so every listing ends in
  // "Ripgrep path not configured". With the path of the image's rg the code
  // behind that error runs: this is how the listing was meant to work.
  ripgrep: {
    find: 'throw new Error("Ripgrep path not configured. Call configureRipgrepPath() at startup.")',
    replace: 'return "/usr/bin/rg"',
  },
};

const wanted = (process.env.GROKBOT_COMPARE_PATCHES ?? '').split(',').filter(Boolean);
delete process.env.GROKBOT_COMPARE_PATCHES;
for (const name of wanted) {
  if (!Object.hasOwn(patches, name)) throw new Error(`preload.cjs: unknown patch ${name}`);
}

const compile = Module.prototype._compile;
Module.prototype._compile = function (source, filename) {
  const dir = path.dirname(filename);
  if (path.basename(dir) === 'local-exec-daemon') {
    // main.cjs comes first: every patch is checked before the daemon runs.
    if (path.basename(filename) === 'main.cjs') {
      const files = fs.readdirSync(dir).filter(name => name.endsWith('.cjs')).map(name => fs.readFileSync(path.join(dir, name), 'utf8'));
      for (const name of wanted) {
        const places = files.reduce((n, text) => n + text.split(patches[name].find).length - 1, 0);
        if (places !== 1) throw new Error(`preload.cjs: patch ${name} matches ${places} places, want 1`);
      }
    }
    for (const name of wanted) source = source.split(patches[name].find).join(patches[name].replace);
  }
  return compile.call(this, source, filename);
};
