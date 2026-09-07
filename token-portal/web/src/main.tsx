import 'antd/dist/reset.css';
// 令牌页视觉规范。放在 antd reset 之后：自绘块的类名与 antd 不重叠，
// 但用到的 CSS 变量须晚于 reset 定义，否则被 reset 的 :root 覆盖。
import './styles/prototype.css';
// DatePicker 的月份/星期名依赖 dayjs 的 locale，须显式引入否则回退英文
import 'dayjs/locale/zh-cn';
import dayjs from 'dayjs';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { BrowserRouter } from 'react-router-dom';
import App from './App';

dayjs.locale('zh-cn');

const root = document.getElementById('root');
if (!root) throw new Error('#root not found');

createRoot(root).render(
  <StrictMode>
    <BrowserRouter>
      <App />
    </BrowserRouter>
  </StrictMode>,
);
