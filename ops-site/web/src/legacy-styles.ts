// 旧 Feature 页面共享样式层的构建入口，产物为 dist/tailwind.css（见 vite.config.ts）。
// 导入顺序与迁移前 main.tsx 相同，保证旧页面的层叠顺序不变。
import './styles.css'
import './legacy.css'
import './benchmark.css'
