function can(boot, id) {
  const level = boot && boot.perms && boot.perms[id];
  return level === 'read' || level === 'write';
}

const AUTH_LABELS = {
  auth_code: '获取钉钉免登授权码',
  network: '连接运管站',
  server_login: '运管站身份验证',
  app_token: '服务端获取应用凭证',
  user_identity: '服务端换取钉钉用户身份',
  approval_store: '保存绑定申请',
  binding: '账号绑定审批',
  authorization_check: '检查当前账号权限'
};

function authView(error) {
  const state = error && error.reason === 'binding_pending' ? 'pending' :
    error && error.reason === 'binding_blocked' ? 'blocked' : 'error';
  const title = state === 'pending' ? '等待管理员审批' : state === 'blocked' ? '访问权限已停用' : '身份验证未完成';
  const message = state === 'pending' ? '你的绑定申请已自动提交。管理员审批通过后，点击下方按钮即可进入工作台。' :
    state === 'blocked' ? '请联系运管站管理员重新开放绑定申请或启用账号。' :
    error && error.message || '免登失败，请重新验证身份。';
  const stage = AUTH_LABELS[error && error.stage] || '身份与权限检查';
  const parts = [stage];
  if (error && error.sdkCode !== null && error.sdkCode !== undefined) parts.push('钉钉错误码 ' + error.sdkCode);
  if (error && error.platformCode) parts.push('平台错误码 ' + error.platformCode);
  if (error && error.upstreamHTTPStatus) parts.push('上游 HTTP ' + error.upstreamHTTPStatus);
  if (error && error.code >= 400) parts.push('HTTP ' + error.code);
  if (error && error.reason) parts.push(error.reason);
  if (error && error.detail) parts.push(error.detail);
  return {
    authReady: false, authState: state, authTitle: title, authMessage: message,
    authDetail: state === 'pending' || state === 'blocked' ? '' : parts.join(' · '),
    authButton: state === 'pending' || state === 'blocked' ? '刷新审批状态' : '重新免登',
    loading: false, denied: true
  };
}

module.exports = { can, authView };
