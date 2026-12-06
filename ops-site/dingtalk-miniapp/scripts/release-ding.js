// The release project contains only runtime files, never .env, tests, scripts or publishing credentials.
const fs = require('fs');
const os = require('os');
const path = require('path');
const { spawn } = require('child_process');
const { safeTrace, safeDiagnostic } = require('./sdk-trace');

function copyRuntime(source, destination) {
  fs.mkdirSync(destination, { recursive: true });
  for (const entry of fs.readdirSync(source, { withFileTypes: true })) {
    const from = path.join(source, entry.name);
    const to = path.join(destination, entry.name);
    if (entry.isDirectory()) copyRuntime(from, to);
    else if (entry.isFile() && /\.(js|json|axml|acss|png|jpg|jpeg|gif|svg|webp|ttf|woff2?)$/i.test(entry.name)) {
      fs.copyFileSync(from, to);
    } else {
      throw new Error('Unexpected file in runtime directory: ' + entry.name);
    }
  }
}

function removeTree(dir) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const target = path.join(dir, entry.name);
    if (entry.isDirectory()) removeTree(target);
    else fs.unlinkSync(target);
  }
  fs.rmdirSync(dir);
}

function stageRuntime(root, stage, generatedApp) {
  for (const file of ['app.json', 'app.acss', 'mini.project.json']) {
    fs.copyFileSync(path.join(root, file), path.join(stage, file));
  }
  fs.writeFileSync(path.join(stage, 'app.js'), generatedApp);
  for (const directory of ['pages', 'services']) {
    copyRuntime(path.join(root, directory), path.join(stage, directory));
  }
}

function release(root, config, command, args, generatedApp) {
  if (args.some(arg => /^--(?:token|miniAppId|override|host)(?:=|$)/.test(arg))) {
    throw new Error('Release credential and host overrides are not permitted');
  }
  const token = config.DINGTALK_API_TOKEN;
  const stage = fs.mkdtempSync(path.join(os.tmpdir(), 'ops-ding-release-'));
  let cleaned = false;
  const cleanup = () => {
    if (cleaned) return;
    cleaned = true;
    removeTree(stage);
  };
  process.on('exit', cleanup);
  try {
    stageRuntime(root, stage, generatedApp);
    // The CLI reads the project metadata, but the publishing token is never written to disk.
    fs.writeFileSync(path.join(stage, 'ding.config.json'), JSON.stringify({
      type: 'mp',
      version: config.DINGTALK_VERSION,
      corpId: config.DINGTALK_CORP_ID
    }, null, 2), { mode: 0o600 });
    const useSDK = config.DINGTALK_RELEASE_ENGINE === 'sdk';
    const argument = name => {
      const index = args.indexOf(name);
      return index >= 0 ? args[index + 1] : '';
    };
    if (useSDK && args.some(arg => arg === '--debug' || arg === '--override')) {
      throw new Error('Debug and override modes are not supported by headless release');
    }
    const childArgs = useSDK
      ? [path.join(__dirname, 'release-sdk.js'), command, argument('--page') || 'pages/home/index', argument('--query') || '']
      : [command, ...args, '--miniAppId', config.DINGTALK_MINI_APP_ID, '--token', token];
    const childEnv = Object.assign({}, process.env);
    delete childEnv.DINGTALK_API_TOKEN;
    delete childEnv.NODE_DEBUG;
    delete childEnv.DEBUG;
    if (useSDK) {
      Object.assign(childEnv, {
        DINGTALK_API_TOKEN: token,
        DINGTALK_MINI_APP_ID: config.DINGTALK_MINI_APP_ID,
        DINGTALK_CORP_ID: config.DINGTALK_CORP_ID,
        DINGTALK_VERSION: config.DINGTALK_VERSION,
        DINGTALK_SDK_MODULE: config.DINGTALK_SDK_MODULE
      });
    }
    const child = spawn(useSDK ? process.execPath : 'ding', childArgs, {
      cwd: stage, env: childEnv, stdio: ['ignore', 'pipe', 'pipe']
    });
    // Old CLI versions can catch cloud errors and exit with status 0. Require positive result evidence.
    let stdout = '';
    let stderr = '';
    child.stdout.on('data', chunk => { stdout += chunk.toString(); });
    child.stderr.on('data', chunk => { stderr += chunk.toString(); });
    process.on('SIGINT', () => child.kill('SIGINT'));
    process.on('SIGTERM', () => child.kill('SIGTERM'));
    child.on('error', () => {
      process.stderr.write('Could not start DingTalk CLI\n');
      process.exitCode = 1;
    });
    child.on('close', (code, signal) => {
      const combined = stdout + '\n' + stderr;
      const clean = combined.replace(/\x1b\[[0-?]*[ -/]*[@-~]/g, '');
      // Only fixed phase names, HTTP status numbers and allowlisted diagnostic codes.
      // Even if a third-party SDK prints a full secret-bearing response it stays private.
      if (useSDK) {
        const displayed = new Set();
        for (const line of clean.split(/\r?\n/)) {
          const value = safeTrace(line);
          if (value && !value.includes(token) && !displayed.has(value)) {
            displayed.add(value);
            console.log('DingTalk SDK trace: ' + value);
          }
          const diagnostic = safeDiagnostic(line);
          if (diagnostic && diagnostic.startsWith('preview_status=') &&
              !diagnostic.includes(token) && !displayed.has(diagnostic)) {
            displayed.add(diagnostic);
            console.log('DingTalk SDK diagnostic: ' + diagnostic);
          }
        }
      }
      // Do not emit unfiltered third-party diagnostics: CLI debug logs can contain credentials.
      const scheme = clean.match(/(?:^|\n)\s*scheme:\s*(dingtalk:\/\/[^\s]+|https:\/\/[^\s]+)\s*(?:\n|$)/i);
      const uploaded = clean.match(/本次上传版本号\s*[:：]?\s*(\d+\.\d+\.\d+(?:[-.][A-Za-z0-9.-]+)?)/);
      const success = code === 0 && !signal && (command === 'preview' ? Boolean(scheme) : Boolean(uploaded));
      if (success) {
        if (command === 'preview') {
          // Preview URL is for internal testers only. Fail closed if it unexpectedly contains the publishing token.
          const url = scheme[1];
          if (url.includes(token) || url.includes(encodeURIComponent(token))) {
            process.stderr.write('Unexpected sensitive value in preview result\n');
            process.exitCode = 1;
          } else {
            console.log('DingTalk preview succeeded');
            console.log('Preview URL: ' + url);
            if (process.env.GITHUB_STEP_SUMMARY) fs.appendFileSync(process.env.GITHUB_STEP_SUMMARY, '### DingTalk preview\n\n' + url + '\n');
          }
        } else {
          console.log('DingTalk upload succeeded. Platform version: ' + uploaded[1]);
          if (process.env.GITHUB_STEP_SUMMARY) fs.appendFileSync(process.env.GITHUB_STEP_SUMMARY, '### DingTalk upload\n\nPlatform version: ' + uploaded[1] + '\n');
        }
      } else {
        const category = /cloud_preview_failed|构建失败|build failed/i.test(clean) ? 'cloud build failed' :
          /超时|timeout|overtime/i.test(clean) ? 'build or network timeout' :
          /缺少必要参数|invalid.?token|access.?token|unauthorized|forbidden|401|403/i.test(clean) ? 'credential or permission error (possible)' :
          'no successful preview/upload result returned';
        process.stderr.write('DingTalk release failed: ' + category + ' (exit ' + String(code) + ')\n');
        if (useSDK) {
          for (const line of clean.split(/\r?\n/)) {
            const diagnostic = safeDiagnostic(line);
            if (diagnostic && !diagnostic.startsWith('preview_status=') && !diagnostic.includes(token)) process.stderr.write('DingTalk SDK diagnostic: ' + diagnostic + '\n');
          }
        }
        process.exitCode = 1;
      }
      cleanup();
    });
  } catch (error) {
    cleanup();
    throw error;
  }
}

module.exports = { release, stageRuntime };
