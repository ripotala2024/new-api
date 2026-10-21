import { Outlet } from 'react-router-dom';

/**
 * 嵌入外壳：只有内容，没有顶栏、侧边菜单与登录入口。
 *
 * 供外站 iframe 引用（/embed）。单独做一个外壳而非在 AppLayout 里到处
 * 加 `embedded &&` 判断——后者会让"嵌入时该不该显示"散落在十几个分支里，
 * 漏一处就是在客户页面上露出管理员入口。
 *
 * 背景色不继承 --bg：iframe 里由宿主页决定底色更自然，这里保持透明，
 * 嵌入方想要灰底自己加。
 */
export default function EmbedLayout() {
  return (
    <div style={{ minHeight: '100vh', background: 'var(--bg)' }}>
      <Outlet />
    </div>
  );
}
