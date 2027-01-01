// The pure functions of the desktop client the reference data is taken
// from, by what they do. Each is found in the bundle by an anchor; a release
// that changes one of them fails here with the name of the anchor.
import fs from 'node:fs';
import path from 'node:path';
import util from 'node:util';
import Module, {createRequire} from 'node:module';
import {Bundle} from './bundle.mjs';

// An open file, from memory, as far as the reader uses it.
const handle = bytes => ({
  async read(buffer, offset, length, position) {
    return {bytesRead: bytes.copy(buffer, offset, position, position + length)};
  },
});

// re quotes a minified name for an anchor: names may hold "$".
const re = name => name.replaceAll('$', '\\$');

// open loads the daemon's bundle of an unpacked desktop client; dist is its
// app/dist directory. Since 1.14 the daemon is two files: the channel and
// what it does itself, and the runtime of the exec requests.
export function open(dist) {
  const main = new Bundle(path.join(dist, 'local-exec-daemon', 'main.cjs'));
  const daemon = new Bundle(path.join(dist, 'local-exec-daemon', 'local-exec-machine-runtime.cjs'));
  const version = JSON.parse(fs.readFileSync(path.join(dist, '..', 'package.json'), 'utf8')).version;

  // applyRange(text, lineCount, args): a read with a line range.
  const ranges = daemon.find('ranges', String.raw`function (ID)\(\w,\w,\w\)\{let \w=ID\(\w,\w==="",\w\);return \w\.applied\?`);
  // readTextStreaming(ctx, {file, handle, stats}, args, encoding, ?): the
  // reader the Linux read executor uses. Since 1.14 it reads from a file that
  // is already open.
  const reader = daemon.find('streamReader',
    String.raw`async function (ID)\(\w,\{file:\w,handle:\w,stats:\w\},\w,\w,\w\)\{let \w=\w\.size,\w=\w\.offset!==void 0\|\|\w\.limit!==void 0,`);
  // What the executor does to the reader's content when max_chars cut it.
  const trim = daemon.find('trimToMaxChars',
    String.raw`function (ID)\(\w,\w,\w\)\{if\(!\w\|\|\w\.maxChars===void 0\|\|\w\.length-1<=\w\.maxChars\)return \w;`);
  const mostlyUtf8 = daemon.find('mostlyUtf8',
    String.raw`function (ID)\(\w\)\{let \w=0,\w=0,\w=0,\w=0;for\(let \w=0;\w<\w\.length;\w\+\+\)\{let \w=\w\.charCodeAt\(\w\);\w<128\?`);
  const missing = main.find('discoveryMissing', String.raw`function (ID)\(\w\)\{return\{source:\w,found:!1,sessionCount:0,items:\[\]\}\}`);
  // discoveryTitle(text, limit): a text as a discovery title, with keys,
  // links, emails and paths replaced, cut to limit; and the title of a
  // command, its parts joined.
  const title = main.find('discoveryTitle',
    String.raw`function (ID)\(\w,\w=ID\)\{let \w=\w\.replace\(/\\s\+/g," "\)\.trim\(\);for\(let \w of ID\)\w=\w\.replace\(\w,"\[redacted\]"\);`);
  const commandTitle = main.find('commandTitle',
    String.raw`function (ID)\(\w\)\{return ID\(\w\.map\(\w=>${re(title)}\(\w,Number\.POSITIVE_INFINITY\)\)\.join\(":"\),ID\)\}`);
  // parseCommand(command): what a shell command consists of, by the
  // desktop's bash grammar; and denylist({command, parsingResult,
  // blockedCommands}): why an administrator's denylist refuses it, if it does.
  // Since 1.4 parseCommand is async (it may hand the parse to a worker).
  const parse = daemon.find('parseCommand', String.raw`=new ID\(\(await (ID)\(\w\)\)\.structured\),`);
  // The worker it may hand the parse to is declared without a value and set
  // by nothing in the daemon: the parse runs in place.
  daemon.stub(daemon.find('parseWorker', String.raw`async function ${re(parse)}\(\w\)\{return (ID)===void 0\?`), undefined);
  const denylist = daemon.find('denylist',
    String.raw`function (ID)\(\{command:\w,parsingResult:\w,blockedCommands:\w\}\)\{if\(\w\.length===0\)return;`);
  // The grammar is a native module of the client; node-gyp-build, which it
  // loads itself with, is found through NODE_PATH.
  const deps = path.join(dist, 'deps');
  const depsRequire = name => {
    if (!(process.env.NODE_PATH ?? '').split(path.delimiter).includes(deps)) {
      process.env.NODE_PATH = [deps, process.env.NODE_PATH].filter(Boolean).join(path.delimiter);
      Module._initPaths();
    }
    return createRequire(path.join(deps, 'index.js'))(name);
  };
  daemon.module('tree-sitter', () => depsRequire('tree-sitter'));
  daemon.module('tree-sitter-bash', () => depsRequire('tree-sitter-bash'));
  const header = daemon.find('terminalHeader', String.raw`function (ID)\(\w\)\{let \w=String\(\w\.runningForMs\)\.padEnd\(`);
  // getFormatForFile's classifier of the start of a file, and the function
  // that cuts a chunk at a character boundary first. Since 1.16 they take a
  // rule for what is binary, which the read executor does not give.
  const classify = daemon.find('classifyFormat', String.raw`function (ID)\(\w,\w\)\{if\(\w\.length===0\)return ID\(\);if\(\w\?\.rule==="thirtyPercent"&&ID\(\w\)\)return ID\(\w\);let \w=ID\(\w\)\?\?ID\(\w\);`);
  // Since 1.3 what takes jschardet is a function of its own, asked when the
  // classifier has no answer.
  const detect = daemon.find('detectFormat', String.raw`function ID\(\w,\w\)\{return ${re(classify)}\(\w,\w\)\?\?(ID)\(\w\)\}`);
  const classifyAll = daemon.find('classifyAll', String.raw`function (ID)\(\w,\w\)\{return ${re(classify)}\(\w,\w\)\?\?${re(detect)}\(\w\)\}`);
  const format = daemon.find('format', String.raw`function (ID)\(\w,\w\)\{return ${re(classifyAll)}\(\w\.length===ID\?ID\(\w\):\w,\w\)\}`);
  // Since 1.14 with a limit of 3000 for the long side of a thin image.
  const fit = daemon.find('imageFit',
    String.raw`function (ID)\(\w,\w,\w=ID\)\{let \w=ID\(\w,\w,\w\),\w=ID\(\w\.width,\w\.height\);return \w===void 0\?`);

  // Since 1.9: the computer's name the daemon greets and the app registers
  // with, from the platform, host name and /etc/machine-info it is given.
  const computerName = main.find('computerName',
    String.raw`async function (ID)\(\w=\{\}\)\{let \w=\w\.platform\?\?process\.platform,\w=\w\.hostname\?\?ID\.hostname,`);

  // Since 1.11: the other names the denylist tries a simple command by (its
  // executable unquoted, by base name, without ".exe"), with its arguments.
  const nameForms = daemon.find('nameForms',
    String.raw`function (ID)\(\w,\w\)\{let \w=ID\(\w\),\w=ID\(\w\);if\(\w===void 0\)return\[\];let \w=\w===\w\?\[\]:`);

  // What the functions reach outside themselves.
  const classifySource = daemon.functionSource(classify);
  // jschardet is not run: inputs that would reach it are left out.
  daemon.stub(daemon.find('jschardet', String.raw`(ID)\.detect\(`, daemon.functionSource(detect)), {
    detect() { throw new Error('jschardet'); },
  });
  const decode = String.raw`(ID)\.decode\(\w\.subarray\(0,ID\),(?:ID)\((?:ID)\(\w\)\)\)`;
  daemon.stub(daemon.find('iconv', decode, classifySource), {
    decode: (bytes, encoding) => new util.TextDecoder(encoding.startsWith('utf-16') ? encoding : 'utf-8').decode(bytes),
  });
  // The two functions that turn an encoding's label into iconv's name.
  daemon.stub(daemon.find('iconvName', decode.replace('(ID)', 'ID').replace('(?:ID)', '(ID)'), classifySource), name => name);
  daemon.stub(daemon.find('encodingLabel', decode.replace('(ID)', 'ID').replace(String.raw`(?:ID)\((?:ID)`, 'ID\\((ID)'), classifySource),
    name => name.toLowerCase());

  return {
    version,
    symbols: {...main.symbols, ...daemon.symbols},
    ranges: (text, args) => daemon.call(ranges, text, text.split('\n').length, args),
    // A read of text as the Linux read executor runs it.
    async stream(text, args) {
      const encoding = {kind: 'strictUtf8', cacheEncoding: 'utf8'};
      const bytes = Buffer.from(text);
      const file = {file: 'memory', handle: handle(bytes), stats: {size: bytes.length}};
      const context = {signal: {throwIfAborted() {}}, get: () => undefined};
      const result = await daemon.callAsync(reader, context, file, args, encoding, false);
      return {...result, content: daemon.call(trim, result.content, result.truncated, args)};
    },
    mostlyUtf8: lossy => daemon.call(mostlyUtf8, lossy),
    discoveryMissing: source => main.call(missing, source),
    terminalHeader: info => daemon.call(header, info),
    // limit is the longest title, the desktop's 160 if left out; null is no
    // limit.
    discoveryTitle: (text, limit) => (limit === undefined ? main.call(title, text)
      : main.call(title, text, limit ?? Number.POSITIVE_INFINITY)),
    commandTitle: parts => main.call(commandTitle, parts),
    // Whether an administrator's denylist refuses command: the reason, or
    // null, with the commands the desktop found in it.
    async denylist(command, rules) {
      const parsed = (await daemon.callAsync(parse, command)).structured;
      return {
        reason: daemon.call(denylist, {command, parsingResult: parsed, blockedCommands: rules}) ?? null,
        commands: parsed.executableCommands.map(c => c.fullText),
        // Each command's name and argument values, which the name forms
        // (1.11) are made of.
        executables: parsed.executableCommands.map(c => ({name: c.name, args: c.args.map(a => a.value)})),
        parsingFailed: parsed.parsingFailed,
      };
    },
    // The classification of the start of a file, or null if it would take
    // jschardet to tell.
    format(bytes) {
      try {
        const {encoding, isBinaryFile, isImageFile} = daemon.call(format, bytes);
        return {encoding, isBinaryFile, isImageFile};
      } catch (error) {
        if (error.message !== 'jschardet') throw error;
        return null;
      }
    },
    imageFit: (width, height, side) => daemon.call(fit, width, height, side),
    // The other spellings of a simple command, from its name and argument
    // values, as the parser gives them.
    nameForms: (name, args) => daemon.call(nameForms, name, args.map(value => ({type: 'word', value}))),
    // machineInfo is the text of /etc/machine-info, or null if it cannot be
    // read.
    computerName: (machineInfo, hostname, fallback) => main.callAsync(computerName, {
      platform: 'linux', hostname: () => hostname, readTextFile: async () => machineInfo ?? undefined,
      ...(fallback === null ? {} : {fallback}),
    }),
  };
}
