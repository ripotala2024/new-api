const fs = require('fs');
const path = require('path');
const { spawn } = require('child_process');

const root = path.resolve(__dirname, '..');
const envPath = path.join(root, '.env');
const appPath = path.join(root, 'app.js');
const appTemplatePath = path.join(root, 'app.js.template');
const cliConfigPath = path.join(root, 'ding.config.json');
const command = process.argv[2] || 'dev';
const commandArgs = process.argv.slice(3);

function parseDotenv(file) {
  const values = {};
  if (!fs.existsSync(file)) return values;

  for (const rawLine of fs.readFileSync(file, 'utf8').split(/\r?\n/)) {
    const line = rawLine.trim();
    if (!line || line.startsWith('#')) continue;
    const match = line.match(/^(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.*)$/);
    if (!match) continue;
    let value = match[2].trim();
    if (
      (value.startsWith('"') && value.endsWith('"')) ||
      (value.startsWith("'") && value.endsWith("'"))
    ) {
      value = value.slice(1, -1);
    }
    values[match[1]] = value;
  }

  return values;
}

const config = Object.assign({}, parseDotenv(envPath), process.env);
const apiBaseUrl = config.DINGTALK_API_BASE_URL || '';
const corpId = config.DINGTALK_CORP_ID || '';
const miniAppId = config.DINGTALK_MINI_APP_ID || '';
const apiToken = config.DINGTALK_API_TOKEN || '';
const appType = config.DINGTALK_APP_TYPE || 'mp';
const version = config.DINGTALK_VERSION || require('../package.json').version;
const runtimeArgs = commandArgs.slice();

if (command === 'preview') {
  if (config.DINGTALK_PREVIEW_PAGE && !runtimeArgs.includes('--page')) {
    runtimeArgs.push('--page', config.DINGTALK_PREVIEW_PAGE);
  }
  if (config.DINGTALK_PREVIEW_QUERY && !runtimeArgs.includes('--query')) {
    runtimeArgs.push('--query', config.DINGTALK_PREVIEW_QUERY);
  }
}

if (!apiBaseUrl.startsWith('https://')) {
  throw new Error('DINGTALK_API_BASE_URL must be an HTTPS URL');
}
if (!corpId) {
  throw new Error('DINGTALK_CORP_ID is required');
}
if (command === 'preview' || command === 'upload') {
  if (!miniAppId || !apiToken) {
    throw new Error('DINGTALK_MINI_APP_ID and DINGTALK_API_TOKEN are required for preview/upload');
  }
}

const template = fs.readFileSync(appTemplatePath, 'utf8');
if (
  !template.includes('__DINGTALK_API_BASE_URL__') ||
  !template.includes('__DINGTALK_CORP_ID__')
) {
  throw new Error('app.js.template is missing runtime placeholders');
}

const generatedApp = template
  .replace('__DINGTALK_API_BASE_URL__', () => JSON.stringify(apiBaseUrl))
  .replace('__DINGTALK_CORP_ID__', () => JSON.stringify(corpId));

if (command === 'preview' || command === 'upload') {
  if (appType !== 'mp') throw new Error('Release only supports native miniapps');
  if (command === 'preview' && !runtimeArgs.includes('--page')) runtimeArgs.push('--page', 'pages/home/index');
  require('./release-ding').release(root, Object.assign({}, config, { DINGTALK_VERSION: version }), command, runtimeArgs, generatedApp);
  return;
}

const originalApp = fs.readFileSync(appPath, 'utf8');
const originalConfig = fs.existsSync(cliConfigPath)
  ? fs.readFileSync(cliConfigPath, 'utf8')
  : null;
let cleaned = false;

function cleanup() {
  if (cleaned) return;
  cleaned = true;

  try {
    fs.writeFileSync(appPath, originalApp);
    if (originalConfig === null) {
      if (fs.existsSync(cliConfigPath)) fs.unlinkSync(cliConfigPath);
    } else {
      fs.writeFileSync(cliConfigPath, originalConfig);
    }
  } catch (error) {
    process.stderr.write('Failed to restore temporary DingTalk files: ' + error.message + '\n');
  }
}

fs.writeFileSync(appPath, generatedApp);
fs.writeFileSync(
  cliConfigPath,
  JSON.stringify(
    {
      type: appType,
      version,
      miniAppId,
      token: apiToken
    },
    null,
    2
  ) + '\n',
  { mode: 0o600 }
);

const child = spawn('ding', [command, ...runtimeArgs], {
  cwd: root,
  env: process.env,
  stdio: 'inherit'
});

process.on('SIGINT', () => child.kill('SIGINT'));
process.on('SIGTERM', () => child.kill('SIGTERM'));
process.on('exit', cleanup);

child.on('error', error => {
  cleanup();
  process.stderr.write('Failed to start ding CLI: ' + error.message + '\n');
  process.exit(1);
});

child.on('close', code => {
  cleanup();
  process.exit(code === null ? 1 : code);
});
