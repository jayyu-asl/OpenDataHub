#!/usr/bin/env node
import { execFileSync } from 'node:child_process';
import { existsSync, readFileSync, statSync, writeFileSync } from 'node:fs';
import path from 'node:path';

const root = execFileSync('git', ['rev-parse', '--show-toplevel'], { encoding: 'utf8' }).trim();
const baselinePath = path.join(root, '.comment-baseline.json');
const extensions = new Set(['.go', '.rs', '.ts', '.tsx', '.js', '.jsx', '.mjs', '.cjs', '.css']);
const ignoredSegments = new Set(['node_modules', 'vendor', 'target', 'dist', 'prototype', '.venv', '.playwright-mcp']);
const generatedPattern = /\.gen\.(ts|go|rs)$/;

function isCandidate(file) {
  if (file.startsWith('prototype/')) return false;
  if (generatedPattern.test(file)) return false;
  if (file.split('/').some((segment) => ignoredSegments.has(segment))) return false;
  return extensions.has(path.extname(file));
}

function trackedFiles() {
  const output = execFileSync('git', ['ls-files', '-z'], { cwd: root, encoding: 'utf8', maxBuffer: 64 * 1024 * 1024 });
  return output.split('\0').filter(Boolean);
}

let stagedCache = null;

function stagedFiles() {
  if (stagedCache) return stagedCache;
  const output = execFileSync('git', ['diff', '--cached', '--name-only', '-z', '--diff-filter=ACMR'], {
    cwd: root,
    encoding: 'utf8',
    maxBuffer: 64 * 1024 * 1024,
  });
  stagedCache = new Set(output.split('\0').filter(Boolean));
  return stagedCache;
}

function readIndexFile(file) {
  return execFileSync('git', ['show', `:${file}`], {
    cwd: root,
    encoding: 'utf8',
    maxBuffer: 64 * 1024 * 1024,
  });
}

function normalizeLine(raw) {
  return raw.replace(/^[/!]+/, '').trim();
}

function normalizeBlock(raw) {
  return raw
    .split('\n')
    .map((line) => line.replace(/^\s*\*?\s?/, '').trim())
    .filter(Boolean)
    .join('\n');
}

function scan(source, extension) {
  const comments = [];
  const isRust = extension === '.rs';
  const isGo = extension === '.go';
  const isCss = extension === '.css';
  let index = 0;
  let line = 1;
  let mode = 'code';
  let blockStart = 0;
  let blockDepth = 0;
  let blockRaw = '';
  let lineStart = 0;
  let lineRaw = '';
  let quote = '';
  let rawHashes = 0;
  const expressionDepths = [];

  const pushLine = () => {
    comments.push({ line: lineStart, text: normalizeLine(lineRaw) });
  };

  const pushBlock = () => {
    comments.push({ line: blockStart, text: normalizeBlock(blockRaw) });
  };

  while (index < source.length) {
    const current = source[index];
    const next = source[index + 1];

    if (mode === 'line') {
      if (current === '\n') {
        pushLine();
        lineRaw = '';
        mode = 'code';
        line += 1;
      } else {
        lineRaw += current;
      }
      index += 1;
      continue;
    }

    if (mode === 'block') {
      if (current === '\n') line += 1;
      if (isRust && current === '/' && next === '*') {
        blockDepth += 1;
        blockRaw += '/*';
        index += 2;
        continue;
      }
      if (current === '*' && next === '/') {
        blockDepth -= 1;
        if (blockDepth === 0) {
          pushBlock();
          blockRaw = '';
          mode = 'code';
        } else {
          blockRaw += '*/';
        }
        index += 2;
        continue;
      }
      blockRaw += current;
      index += 1;
      continue;
    }

    if (mode === 'string') {
      if (current === '\\') {
        if (next === '\n') line += 1;
        index += 2;
        continue;
      }
      if (current === quote) {
        mode = 'code';
      } else if (current === '\n') {
        line += 1;
      }
      index += 1;
      continue;
    }

    if (mode === 'template') {
      if (current === '\\') {
        if (next === '\n') line += 1;
        index += 2;
        continue;
      }
      if (current === '`') {
        mode = 'code';
        index += 1;
        continue;
      }
      if (current === '$' && next === '{') {
        expressionDepths.push(0);
        mode = 'code';
        index += 2;
        continue;
      }
      if (current === '\n') line += 1;
      index += 1;
      continue;
    }

    if (mode === 'raw') {
      const closing = isGo ? '`' : `"${'#'.repeat(rawHashes)}`;
      if (source.startsWith(closing, index)) {
        mode = 'code';
        index += closing.length;
        continue;
      }
      if (current === '\n') line += 1;
      index += 1;
      continue;
    }

    if (isRust && (current === 'r' || (current === 'b' && next === 'r'))) {
      const prefixLength = current === 'b' ? 2 : 1;
      const previous = index === 0 ? '' : source[index - 1];
      if (!/[\w]/.test(previous)) {
        let cursor = index + prefixLength;
        let hashes = 0;
        while (source[cursor] === '#') {
          hashes += 1;
          cursor += 1;
        }
        if (source[cursor] === '"') {
          rawHashes = hashes;
          mode = 'raw';
          index = cursor + 1;
          continue;
        }
      }
    }

    if (isRust && (current === "'" || (current === 'b' && next === "'"))) {
      const quoteIndex = current === 'b' ? index + 1 : index;
      const bodyStart = quoteIndex + 1;
      if (source[bodyStart] === '\\') {
        let cursor = bodyStart + 1;
        while (cursor < source.length && cursor <= bodyStart + 11 && source[cursor] !== "'") cursor += 1;
        if (source[cursor] === "'") {
          index = cursor + 1;
          continue;
        }
      } else if (source[bodyStart + 1] === "'") {
        index = bodyStart + 2;
        continue;
      }
    }

    if (current === '/' && next === '/' && !isCss) {
      if (source[index - 1] !== ':') {
        lineStart = line;
        lineRaw = '';
        mode = 'line';
        index += 2;
        continue;
      }
    }

    if (current === '/' && next === '*') {
      blockStart = line;
      blockDepth = 1;
      blockRaw = '';
      mode = 'block';
      index += 2;
      continue;
    }

    if (current === '"' || (!isRust && current === "'")) {
      quote = current;
      mode = 'string';
      index += 1;
      continue;
    }

    if (isGo && current === '`') {
      mode = 'raw';
      index += 1;
      continue;
    }

    if (!isRust && !isCss && current === '`') {
      mode = 'template';
      index += 1;
      continue;
    }

    if (expressionDepths.length > 0) {
      const last = expressionDepths.length - 1;
      if (current === '{') {
        expressionDepths[last] += 1;
      } else if (current === '}') {
        if (expressionDepths[last] === 0) {
          expressionDepths.pop();
          mode = 'template';
        } else {
          expressionDepths[last] -= 1;
        }
      }
    }

    if (current === '\n') line += 1;
    index += 1;
  }

  if (mode === 'line') pushLine();
  if (mode === 'block') pushBlock();

  return comments;
}

function collect() {
  const comments = [];
  const staged = stagedFiles();
  for (const file of trackedFiles()) {
    if (!isCandidate(file)) continue;
    let source;
    if (staged.has(file)) {
      source = readIndexFile(file);
    } else {
      const fullPath = path.join(root, file);
      if (!existsSync(fullPath) || !statSync(fullPath).isFile()) continue;
      source = readFileSync(fullPath, 'utf8');
    }
    if (source.includes('\0')) continue;
    for (const comment of scan(source, path.extname(file))) {
      comments.push({ file, line: comment.line, text: comment.text });
    }
  }
  return comments;
}

function counts(comments) {
  const map = new Map();
  for (const comment of comments) {
    const entry = map.get(comment.text);
    if (entry) {
      entry.count += 1;
    } else {
      map.set(comment.text, { count: 1, file: comment.file, line: comment.line });
    }
  }
  return map;
}

function loadBaseline() {
  if (!existsSync(baselinePath)) return new Map();
  const parsed = JSON.parse(readFileSync(baselinePath, 'utf8'));
  if (parsed.format !== 1 || !Array.isArray(parsed.comments)) {
    throw new Error(`${path.relative(root, baselinePath)} is not shaped like {format: 1, comments: [...]}`);
  }
  const map = new Map();
  for (const entry of parsed.comments) {
    if (typeof entry.text !== 'string' || !Number.isInteger(entry.count) || entry.count < 1) {
      throw new Error(`${path.relative(root, baselinePath)} contains an invalid entry`);
    }
    map.set(entry.text, entry.count);
  }
  return map;
}

function writeBaseline(current) {
  const entries = [...current.entries()]
    .sort(([left], [right]) => left.localeCompare(right))
    .map(([text, value]) => ({ text, count: value.count }));
  writeFileSync(baselinePath, `${JSON.stringify({ format: 1, comments: entries }, null, 2)}\n`);
}

function describe(text) {
  return text === '' ? '(empty comment)' : text.replace(/\n/g, ' / ');
}

function check(comments, baseline) {
  const current = counts(comments);
  const added = [];
  for (const [text, entry] of current) {
    const allowed = baseline.get(text) ?? 0;
    if (entry.count > allowed) added.push({ text, entry, allowed });
  }
  const stale = [];
  for (const [text, allowed] of baseline) {
    const count = current.get(text)?.count ?? 0;
    if (count < allowed) stale.push({ text, allowed, count });
  }

  if (added.length === 0 && stale.length === 0) {
    if (comments.length > 0) console.log(`comment lint: ${comments.length} existing comments, none added.`);
    return 0;
  }

  if (added.length > 0) {
    console.error(`comment lint: ${added.length} kinds of comment added (${comments.length} comments in the tree)`);
    for (const { text, entry, allowed } of added) {
      console.error(`  ${entry.file}:${entry.line}  present ${entry.count}, baseline allows ${allowed}`);
      console.error(`    ${describe(text)}`);
    }
    console.error('Comments are not allowed in code: delete it; move a real decision record to docs/adr/; open an issue for a shortcut.');
  }

  if (stale.length > 0) {
    console.error(`comment lint: ${stale.length} stale baseline entries (the comment went away or shrank)`);
    for (const { text, allowed, count } of stale) {
      console.error(`  baseline ${allowed}, present ${count}: ${describe(text)}`);
    }
    console.error('Run node scripts/check-comments.mjs --prune to tighten the baseline.');
  }

  return 1;
}

function report(comments) {
  const sorted = [...comments].sort((left, right) => left.file.localeCompare(right.file) || left.line - right.line);
  console.log(JSON.stringify({ total: sorted.length, comments: sorted }, null, 2));
  return 0;
}

function prune(comments, baseline) {
  const current = counts(comments);
  const added = [];
  for (const [text, entry] of current) {
    const allowed = baseline.get(text) ?? 0;
    if (entry.count > allowed) added.push({ text, entry, allowed });
  }
  if (added.length > 0) {
    console.error(`comment lint: cannot tighten the baseline, first delete the ${added.length} kinds of comment added`);
    for (const { text, entry } of added) {
      console.error(`  ${entry.file}:${entry.line}  ${describe(text)}`);
    }
    return 1;
  }

  let removed = 0;
  for (const [text, allowed] of baseline) {
    const count = current.get(text)?.count ?? 0;
    if (count < allowed) removed += allowed - count;
  }

  writeBaseline(current);
  console.log(`comment lint: baseline tightened, ${removed} records removed, ${comments.length} comments kept.`);
  return 0;
}

const args = process.argv.slice(2);
const mode = args.includes('--report') ? 'report' : args.includes('--prune') ? 'prune' : 'check';
const unknown = args.filter((arg) => !['--report', '--prune', '--check'].includes(arg));
if (unknown.length > 0) {
  console.error(`unknown arguments: ${unknown.join(' ')}`);
  console.error('usage: node scripts/check-comments.mjs [--check|--report|--prune]');
  process.exit(2);
}

const comments = collect();
const baseline = loadBaseline();

if (mode === 'report') process.exit(report(comments));
if (mode === 'prune') process.exit(prune(comments, baseline));
process.exit(check(comments, baseline));
