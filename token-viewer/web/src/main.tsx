import 'antd/dist/reset.css';
// DatePicker 的月份/星期名依赖 dayjs 的 locale，须显式引入否则回退英文
import 'dayjs/locale/zh-cn';
import dayjs from 'dayjs';
import { StrictMode } from 'react';

dayjs.locale('zh-cn');

import { createRoot } from 'react-dom/client';
import App from './App';

const root = document.getElementById('root');
if (!root) throw new Error('#root not found');

createRoot(root).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
