# 灵妙AI文档站点

基于 VitePress 的文档站点，支持多种部署方式。

## 本地开发

```bash
# 安装依赖
bun install

# 启动开发服务器
bun run dev

# 构建静态文件（推荐使用脚本）
./build.sh

# 或手动构建
bun run build

# 预览构建结果
bun run preview
```

## 部署方式

### 方式一：Docker Compose（推荐用于开发/测试）

```bash
# 构建并启动
docker-compose up -d

# 查看日志
docker-compose logs -f

# 停止服务
docker-compose down
```

访问地址：`http://localhost:8080`

### 方式二：静态文件部署（推荐用于生产）

#### 2.1 部署到 Nginx

```bash
# 1. 构建静态文件
bun run build

# 2. 将 .vitepress/dist 目录内容复制到 nginx 根目录
cp -r .vitepress/dist/* /usr/share/nginx/html/

# 3. Nginx 配置示例
# location / {
#     root /usr/share/nginx/html;
#     try_files $uri $uri/ /index.html;
# }
```

#### 2.2 部署到阿里云 OSS

```bash
# 1. 构建静态文件
bun run build

# 2. 使用 ossutil 上传（需先安装并配置 ossutil）
ossutil cp -r .vitepress/dist/ oss://your-bucket-name/ --update

# 3. 在 OSS 控制台配置：
#    - 开启静态网站托管
#    - 设置默认首页：index.html
#    - 设置 404 页面：404.html（可选）
```

#### 2.3 部署到腾讯云 COS

```bash
# 1. 构建静态文件
bun run build

# 2. 使用 coscmd 上传（需先安装并配置 coscmd）
coscmd upload -r .vitepress/dist/ / --delete

# 3. 在 COS 控制台配置：
#    - 开启静态网站
#    - 索引文档：index.html
#    - 错误文档：404.html（可选）
```

### 方式三：Docker 单容器部署

```bash
# 构建镜像
docker build -t lingmiao-docs:latest .

# 运行容器
docker run -d \
  --name lingmiao-docs \
  -p 8080:80 \
  --restart unless-stopped \
  lingmiao-docs:latest
```

## 目录结构

```
docs-site/
├── .vitepress/
│   ├── config.ts          # VitePress 配置
│   ├── theme/             # 自定义主题
│   └── dist/              # 构建输出目录（静态文件）
├── guide/                 # 使用指南
├── api/                   # API 文档
├── tools/                 # 工具配置
├── apps/                  # 第三方应用
├── env/                   # 环境安装
├── token-saving/          # 省 Token 专题
├── faq/                   # 常见问题
├── public/                # 静态资源
├── index.md               # 首页
├── package.json
├── Dockerfile
├── docker-compose.yml
└── README.md
```

## 技术栈

- **框架**：VitePress 1.6.4
- **包管理器**：Bun
- **部署**：Nginx / Docker / OSS

## 注意事项

1. **构建输出**：静态文件位于 `.vitepress/dist` 目录
2. **端口配置**：Docker Compose 默认映射到 `8080` 端口，可在 `docker-compose.yml` 中修改
3. **生产部署**：推荐使用静态文件部署到 CDN/OSS，性能更好且成本更低
4. **SPA 路由**：部署到 Nginx 时需配置 `try_files` 支持 SPA 路由

## 多站点构建

站点身份信息（名称/地址/logo/页脚备案）抽在 `sites/*.config.ts`，正文用占位符（`__SITE_NAME__` / `__API_BASE_URL__` 等），一次源构建产出多站成品。

```bash
bun run build:sites --all        # 构建全部站点
bun run build:sites lingmiao     # 构建指定站点
```

产物在 `dist-sites/<站点id>/`，直接上传 OSS 对应目录：

```bash
ossutil cp -r dist-sites/lingmiao/ oss://your-bucket/lingmiao/ --update
```

### 新增一个站点

1. 拷 `sites/lingmiao.config.ts` 为 `sites/<新id>.config.ts`，改字段。
2. 把该站 logo/favicon 放到 `sites/assets/<新id>/`。
3. `bun run build:sites <新id>`。

占位符定义见 `sites/_schema.ts` 的 `PLACEHOLDER_MAP`（单一事实源）。构建时脚本会校验成品中我方占位符零残留，有残留即报错中止。
