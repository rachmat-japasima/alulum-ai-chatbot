#!/usr/bin/env node
// Validates every example under the knowledge intake operations against its
// documented schema. Uses a small block-YAML reader and JSON-Schema subset so
// CI needs no extra dependency; @redocly/cli still owns general linting.
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const specPath = process.argv[2] ?? 'packages/contracts/openapi/openapi.yaml';
const KNOWLEDGE_OPS = [
  'GET /api/v1/knowledge/intake-policy',
  'GET /api/v1/knowledge/intake-requests/{idempotency_key}',
  'POST /api/v1/knowledge/documents',
  'GET /api/v1/knowledge/documents',
  'GET /api/v1/knowledge/documents/{id}',
  'GET /api/v1/knowledge/documents/{id}/versions',
  'POST /api/v1/knowledge/documents/{id}/versions',
  'GET /api/v1/knowledge/documents/{id}/versions/{version_id}',
  'GET /api/v1/knowledge/documents/{id}/versions/{version_id}/extraction',
  'PUT /api/v1/knowledge/documents/{id}/versions/{version_id}/extraction',
  'POST /api/v1/knowledge/documents/{id}/versions/{version_id}/review',
  'POST /api/v1/knowledge/documents/{id}/versions/{version_id}/publish',
  'POST /api/v1/knowledge/documents/{id}/versions/{version_id}/reprocess',
  'GET /api/v1/knowledge/documents/{id}/versions/{version_id}/source',
  'GET /api/v1/knowledge/documents/{id}/versions/{version_id}/preview',
  'POST /api/v1/knowledge/documents/{id}/archive',
];

function indentOf(line) {
  return line.length - line.trimStart().length;
}

function parseYaml(text) {
  const raw = text.split(/\r?\n/);
  let index = 0;

  const nextContent = () => {
    while (index < raw.length) {
      const line = raw[index];
      if (line.trim() === '' || line.trimStart().startsWith('#')) {
        index += 1;
        continue;
      }
      return line;
    }
    return null;
  };

  function blockScalar(parentIndent) {
    const body = [];
    let contentIndent = null;
    while (index < raw.length) {
      const line = raw[index];
      if (line.trim() === '') {
        body.push('');
        index += 1;
        continue;
      }
      const indent = indentOf(line);
      if (indent <= parentIndent) break;
      if (contentIndent === null) contentIndent = indent;
      body.push(line.slice(Math.min(contentIndent, indent)));
      index += 1;
    }
    while (body.length > 0 && body[body.length - 1] === '') body.pop();
    return body.join('\n');
  }

  function splitKey(line) {
    let quote = null;
    for (let i = 0; i < line.length; i += 1) {
      const ch = line[i];
      if (quote) {
        if (ch === quote) quote = null;
        continue;
      }
      if (ch === '"' || ch === "'") {
        quote = ch;
        continue;
      }
      if (ch === ':' && (i + 1 === line.length || line[i + 1] === ' ')) {
        const rawKey = line.slice(0, i).trim();
        const key = rawKey.startsWith('"') || rawKey.startsWith("'") ? parseFlowScalar(rawKey) : rawKey;
        return [key, line.slice(i + 1).trim()];
      }
    }
    return null;
  }

  function parseNode(indent) {
    const line = nextContent();
    if (!line || indentOf(line) !== indent) return null;
    if (line.trimStart().startsWith('- ')) return parseList(indent);
    return parseMap(indent);
  }

  function parseList(indent) {
    const list = [];
    for (;;) {
      const line = nextContent();
      if (!line || indentOf(line) !== indent || !line.trimStart().startsWith('- ')) break;
      const rest = line.trimStart().slice(2).trim();
      index += 1;
      if (rest === '') {
        list.push(parseNode(indent + 2));
        continue;
      }
      const pair = splitKey(rest);
      if (!pair) {
        list.push(parseFlowScalar(rest));
        continue;
      }
      const item = {};
      const [key, value] = pair;
      item[key] = value === '' ? parseNode(indent + 4) : parseInline(value, indent);
      for (;;) {
        const sibling = nextContent();
        if (!sibling || indentOf(sibling) <= indent) break;
        if (indentOf(sibling) !== indent + 2) break;
        index += 1;
        const siblingPair = splitKey(sibling.trim());
        if (!siblingPair) throw new Error(`unsupported list item line: ${sibling}`);
        const [siblingKey, siblingValue] = siblingPair;
        item[siblingKey] = siblingValue === '' ? parseNode(indent + 4) : parseInline(siblingValue, indent + 2);
      }
      list.push(item);
    }
    return list;
  }

  function parseMap(indent) {
    const map = {};
    for (;;) {
      const line = nextContent();
      if (!line || indentOf(line) !== indent) break;
      if (line.trimStart().startsWith('- ')) break;
      const pair = splitKey(line.trim());
      if (!pair) throw new Error(`unsupported mapping line: ${line}`);
      const [key, value] = pair;
      index += 1;
      map[key] = value === '' ? parseNode(indent + 2) : parseInline(value, indent);
    }
    return map;
  }

  function parseInline(value, parentIndent) {
    if (value === '|' || value === '|-' || value === '>' || value === '>-') {
      return blockScalar(parentIndent);
    }
    return parseFlowScalar(value);
  }

  function parseFlowScalar(source) {
    let i = 0;
    const skip = () => {
      while (i < source.length && /\s/.test(source[i])) i += 1;
    };
    const parseValue = () => {
      skip();
      const ch = source[i];
      if (ch === '{') return parseMapFlow();
      if (ch === '[') return parseListFlow();
      if (ch === '"' || ch === "'") return parseQuoted();
      const start = i;
      while (i < source.length && !',]}'.includes(source[i])) i += 1;
      return plainScalar(source.slice(start, i).trim());
    };
    const parseQuoted = () => {
      const quote = source[i];
      i += 1;
      let out = '';
      while (i < source.length && source[i] !== quote) {
        if (quote === '"' && source[i] === '\\' && i + 1 < source.length) {
          const escape = source[i + 1];
          const table = { n: '\n', t: '\t', '"': '"', '\\': '\\' };
          out += table[escape] ?? escape;
          i += 2;
          continue;
        }
        out += source[i];
        i += 1;
      }
      i += 1;
      return out;
    };
    const parseKey = () => {
      skip();
      if (source[i] === '"' || source[i] === "'") return parseQuoted();
      const start = i;
      while (i < source.length && source[i] !== ':' && source[i] !== ',' && !']}'.includes(source[i])) i += 1;
      return source.slice(start, i).trim();
    };
    const parseMapFlow = () => {
      i += 1;
      const out = {};
      for (;;) {
        skip();
        if (source[i] === '}') {
          i += 1;
          return out;
        }
        const key = parseKey();
        skip();
        if (source[i] !== ':') throw new Error(`flow mapping missing ':': ${source}`);
        i += 1;
        out[key] = parseValue();
        skip();
        if (source[i] === ',') i += 1;
      }
    };
    const parseListFlow = () => {
      i += 1;
      const out = [];
      for (;;) {
        skip();
        if (source[i] === ']') {
          i += 1;
          return out;
        }
        out.push(parseValue());
        skip();
        if (source[i] === ',') i += 1;
      }
    };
    return parseValue();
  }

  function plainScalar(text) {
    if (text === '' || text === 'null' || text === '~') return null;
    if (text === 'true') return true;
    if (text === 'false') return false;
    if (/^-?(0|[1-9][0-9]*)(\.[0-9]+)?$/.test(text)) return Number(text);
    return text;
  }

  index = 0;
  return parseNode(0);
}

function resolvePointer(document, ref) {
  if (!ref.startsWith('#/')) return null;
  let node = document;
  for (const token of ref.slice(2).split('/')) {
    const key = decodeURIComponent(token.replace(/~1/g, '/').replace(/~0/g, '~'));
    node = node?.[key];
    if (node === undefined) return null;
  }
  return node;
}

function resolveSchema(document, schema) {
  let current = schema;
  for (let depth = 0; current?.$ref && depth < 20; depth += 1) {
    current = resolvePointer(document, current.$ref);
  }
  return current;
}

function typeMatches(value, type) {
  switch (type) {
    case 'object': return value !== null && typeof value === 'object' && !Array.isArray(value);
    case 'array': return Array.isArray(value);
    case 'string': return typeof value === 'string';
    case 'integer': return Number.isInteger(value);
    case 'number': return typeof value === 'number';
    case 'boolean': return typeof value === 'boolean';
    case 'null': return value === null;
    default: return true;
  }
}

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
const DATE_TIME = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$/;

export function validate(document, value, schema, path, errors) {
  if (schema === true) return;
  if (schema === false) {
    errors.push(`${path}: rejected by false schema`);
    return;
  }
  const resolved = resolveSchema(document, schema);
  if (!resolved) return;
  if (resolved === true) return;
  if (resolved === false) {
    errors.push(`${path}: rejected by false schema`);
    return;
  }
  for (const sub of resolved.allOf ?? []) {
    validate(document, value, sub, path, errors);
  }
  if (resolved.if) {
    const conditionErrors = [];
    validate(document, value, resolved.if, path, conditionErrors);
    if (conditionErrors.length === 0) {
      if (resolved.then) validate(document, value, resolved.then, path, errors);
    } else if (resolved.else) {
      validate(document, value, resolved.else, path, errors);
    }
  }
  if (resolved.oneOf) {
    const matches = resolved.oneOf.filter((option) => {
      const nested = [];
      validate(document, value, option, path, nested);
      return nested.length === 0;
    });
    if (matches.length !== 1) errors.push(`${path}: expected exactly one matching oneOf branch`);
  }
  if (resolved.enum && !resolved.enum.some((item) => JSON.stringify(item) === JSON.stringify(value))) {
    errors.push(`${path}: ${JSON.stringify(value)} is not one of ${JSON.stringify(resolved.enum)}`);
  }
  if (resolved.const !== undefined && JSON.stringify(value) !== JSON.stringify(resolved.const)) {
    errors.push(`${path}: expected const ${JSON.stringify(resolved.const)}`);
  }
  if (resolved.type) {
    const types = Array.isArray(resolved.type) ? resolved.type : [resolved.type];
    if (!types.some((type) => typeMatches(value, type))) {
      errors.push(`${path}: expected type ${types.join('|')}, got ${value === null ? 'null' : typeof value}`);
      return;
    }
  }
  if (typeof value === 'string') {
    const length = [...value].length;
    if (resolved.minLength !== undefined && length < resolved.minLength) errors.push(`${path}: shorter than ${resolved.minLength}`);
    if (resolved.maxLength !== undefined && length > resolved.maxLength) errors.push(`${path}: longer than ${resolved.maxLength}`);
    if (resolved.pattern && !new RegExp(resolved.pattern).test(value)) errors.push(`${path}: does not match ${resolved.pattern}`);
    if (resolved.format === 'uuid' && !UUID.test(value)) errors.push(`${path}: invalid uuid`);
    if (resolved.format === 'date-time' && !DATE_TIME.test(value)) errors.push(`${path}: invalid date-time`);
  }
  if (typeof value === 'number') {
    if (resolved.minimum !== undefined && value < resolved.minimum) errors.push(`${path}: below minimum ${resolved.minimum}`);
    if (resolved.maximum !== undefined && value > resolved.maximum) errors.push(`${path}: above maximum ${resolved.maximum}`);
  }
  if (Array.isArray(value) && resolved.items) {
    if (resolved.maxItems !== undefined && value.length > resolved.maxItems) errors.push(`${path}: more than ${resolved.maxItems} items`);
    value.forEach((item, index) => validate(document, item, resolved.items, `${path}[${index}]`, errors));
  }
  if (value !== null && typeof value === 'object' && !Array.isArray(value)) {
    for (const required of resolved.required ?? []) {
      if (!(required in value)) errors.push(`${path}: missing required property ${required}`);
    }
    const properties = resolved.properties ?? {};
    for (const [key, item] of Object.entries(value)) {
      if (Object.prototype.hasOwnProperty.call(properties, key)) {
        validate(document, item, properties[key], `${path}.${key}`, errors);
      } else if (resolved.additionalProperties === false) {
        errors.push(`${path}: unexpected property ${key}`);
      }
    }
  }
}

function collectExamples(operation, label, collected) {
  const visit = (node, path) => {
    if (node === null || typeof node !== 'object') return;
    if (Array.isArray(node)) {
      node.forEach((item, index) => visit(item, `${path}[${index}]`));
      return;
    }
    for (const [key, value] of Object.entries(node)) {
      if (key === 'example') {
        const schema = node.schema;
        if (schema) collected.push({ label, where: `${path}.example`, value, schema });
      } else if (key !== 'examples') {
        visit(value, `${path}.${key}`);
      }
    }
  };
  visit(operation, '');
}

export function schemaAccepts(document, schemaName, value) {
  const schema = document.components?.schemas?.[schemaName];
  if (!schema) return false;
  const errors = [];
  validate(document, value, schema, schemaName, errors);
  return errors.length === 0;
}

function validateKnowledgeExtractionFixtures(document) {
  const base = {
    provider: 'deepseek',
    purpose: 'text_recognition',
    attempts: 2,
    succeeded_pages: 2,
    input_tokens: 1000,
    output_tokens: 100,
  };
  const neuralwatt = {
    ...base,
    provider: 'neuralwatt',
    model: 'deepseek-v4.1-flash-flex',
    service_tier: 'flex-35',
    cached_input_tokens: 200,
    estimated_cost_usd: 0.000228,
  };
  const allow = [
    ['deepseek exact six fields', base],
    ['neuralwatt complete fixture', neuralwatt],
    ['neuralwatt without optional energy', neuralwatt],
    ['neuralwatt with energy in bounds', { ...neuralwatt, energy_joules: 120 }],
    ['neuralwatt zero bounds', { ...neuralwatt, input_tokens: 0, output_tokens: 0, cached_input_tokens: 0, estimated_cost_usd: 0, energy_joules: 0 }],
    ['neuralwatt flex-10', { ...neuralwatt, service_tier: 'flex-10' }],
  ];
  const reject = [
    ['deepseek with model', { ...base, model: 'deepseek-v4.1-flash-flex' }],
    ['deepseek with service tier', { ...base, service_tier: 'flex-35' }],
    ['deepseek with cached tokens', { ...base, cached_input_tokens: 0 }],
    ['deepseek with energy', { ...base, energy_joules: 0 }],
    ['deepseek with estimated cost', { ...base, estimated_cost_usd: 0 }],
    ['neuralwatt missing model', { ...neuralwatt, model: undefined }],
    ['neuralwatt missing service tier', { ...neuralwatt, service_tier: undefined }],
    ['neuralwatt missing cached tokens', { ...neuralwatt, cached_input_tokens: undefined }],
    ['neuralwatt missing estimated cost', { ...neuralwatt, estimated_cost_usd: undefined }],
    ['neuralwatt unknown provider', { ...neuralwatt, provider: 'future-v9' }],
    ['neuralwatt wrong model enum', { ...neuralwatt, model: 'deepseek-v4.1-flash-flex-speed' }],
    ['neuralwatt wrong tier enum', { ...neuralwatt, service_tier: 'flex-50' }],
    ['neuralwatt null model', { ...neuralwatt, model: null }],
    ['neuralwatt null cached tokens', { ...neuralwatt, cached_input_tokens: null }],
    ['neuralwatt null estimated cost', { ...neuralwatt, estimated_cost_usd: null }],
    ['neuralwatt null energy', { ...neuralwatt, energy_joules: null }],
    ['neuralwatt negative tokens', { ...neuralwatt, output_tokens: -1 }],
    ['neuralwatt input over bound', { ...neuralwatt, input_tokens: 500000001 }],
    ['neuralwatt cached over bound', { ...neuralwatt, cached_input_tokens: 500000001 }],
    ['neuralwatt cost over bound', { ...neuralwatt, estimated_cost_usd: 1000000.000001 }],
    ['neuralwatt energy over bound', { ...neuralwatt, energy_joules: 1000000.000001 }],
    ['neuralwatt unknown key', { ...neuralwatt, raw_body: 'secret' }],
  ];
  const errors = [];
  for (const [name, value] of allow) {
    if (!schemaAccepts(document, 'KnowledgeExtractionOCR', value)) {
      errors.push(`KnowledgeExtractionOCR fixture must validate: ${name}`);
    }
  }
  for (const [name, value] of reject) {
    if (schemaAccepts(document, 'KnowledgeExtractionOCR', value)) {
      errors.push(`KnowledgeExtractionOCR fixture must fail: ${name}`);
    }
  }
  for (const code of ['OCR_TIER_MISMATCH', 'OCR_COST_LIMIT']) {
    if (!schemaAccepts(document, 'KnowledgeFailureCode', code)) {
      errors.push(`KnowledgeFailureCode must accept ${code}`);
    }
  }
  if (schemaAccepts(document, 'KnowledgeFailureCode', 'OCR_FUTURE_CODE')) {
    errors.push('KnowledgeFailureCode must reject unknown codes');
  }
  return errors;
}

export function loadDocument(specPath = 'packages/contracts/openapi/openapi.yaml') {
  return parseYaml(readFileSync(specPath, 'utf8'));
}

export function runValidator(specPath = process.argv[2] ?? 'packages/contracts/openapi/openapi.yaml') {
  const document = loadDocument(specPath);
  const operations = [];
  for (const [path, item] of Object.entries(document.paths ?? {})) {
    for (const [method, operation] of Object.entries(item ?? {})) {
      if (!['get', 'post', 'put', 'patch', 'delete'].includes(method)) continue;
      if (!path.startsWith('/api/v1/knowledge')) continue;
      operations.push({ key: `${method.toUpperCase()} ${path}`, operation, path });
    }
  }

  const errors = [];
  const documented = new Set(operations.map((entry) => entry.key));
  for (const expected of KNOWLEDGE_OPS) {
    if (!documented.has(expected)) errors.push(`missing knowledge operation ${expected}`);
  }
  for (const key of documented) {
    if (!KNOWLEDGE_OPS.includes(key)) errors.push(`unexpected knowledge operation ${key}`);
  }

  const examples = [];
  for (const entry of operations) {
    collectExamples(entry.operation, entry.key, examples);
  }
  for (const example of examples) {
    validate(document, example.value, example.schema, `${example.label}${example.where}`, errors);
  }
  errors.push(...validateKnowledgeExtractionFixtures(document));
  return { errors, operations, examples };
}

function isMainModule() {
  return process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url);
}

if (isMainModule()) {
  const { errors, operations, examples } = runValidator();
  if (errors.length > 0) {
    for (const error of errors) console.error(`FAIL ${error}`);
    process.exit(1);
  }
  console.log(`Validated ${operations.length} knowledge operations and ${examples.length} examples against ${process.argv[2] ?? 'packages/contracts/openapi/openapi.yaml'}.`);
}
