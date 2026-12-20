// i18n 检查：收集源码中 t('…') 的静态键与 extra-keys.json，对比 en.ts，缺翻译或占位符不一致时失败
const ts = require('typescript');
const fs = require('fs'); const path = require('path');
const ROOT = path.join(__dirname, '..', 'src');
const keys = new Map();
(function walk(d) { for (const f of fs.readdirSync(d)) { const p = path.join(d, f);
  if (fs.statSync(p).isDirectory()) walk(p); else if (/\.tsx?$/.test(f) && !/\.test\./.test(f) && !p.includes('/i18n/')) {
    const sf = ts.createSourceFile(p, fs.readFileSync(p, 'utf8'), ts.ScriptTarget.Latest, true, f.endsWith('x') ? ts.ScriptKind.TSX : ts.ScriptKind.TS);
    (function v(n) { if (ts.isCallExpression(n) && ts.isIdentifier(n.expression) && n.expression.text === 't' && n.arguments[0] && ts.isStringLiteral(n.arguments[0]))
      keys.set(n.arguments[0].text, path.relative(ROOT, p)); ts.forEachChild(n, v); })(sf); } } })(ROOT);
const extra = JSON.parse(fs.readFileSync(path.join(ROOT, 'i18n/extra-keys.json'), 'utf8'));  // 动态键（数据值、常量标签）
for (const k of extra) keys.set(k, 'extra-keys.json');
const enSrc = fs.readFileSync(path.join(ROOT, 'i18n/en.ts'), 'utf8');
const sf = ts.createSourceFile('en.ts', enSrc, ts.ScriptTarget.Latest, true);
const en = new Map();
(function v(n) { if (ts.isPropertyAssignment(n) && (ts.isStringLiteral(n.name) || ts.isIdentifier(n.name))) en.set(n.name.text, n.initializer.text); ts.forEachChild(n, v); })(sf);
const missing = [...keys.keys()].filter((k) => !en.has(k));
const unused = [...en.keys()].filter((k) => !keys.has(k));
const badVars = [...keys.keys()].filter((k) => en.has(k) && (k.match(/\{\w+\}/g) || []).sort().join() !== (en.get(k).match(/\{\w+\}/g) || []).sort().join());
console.log(`keys=${keys.size} translated=${keys.size - missing.length} missing=${missing.length} unused=${unused.length} placeholder-mismatch=${badVars.length}`);
if (badVars.length) console.log('placeholder mismatch:', badVars.slice(0, 20));
if (missing.length || badVars.length) { console.log('missing:', missing.slice(0, 30)); process.exit(1); }
