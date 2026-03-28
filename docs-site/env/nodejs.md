# Node.js 安装

部分 AI 编程工具（如 Claude Code）需要 Node.js 环境。

## Windows

1. 访问 [Node.js 官网](https://nodejs.org/) 下载 LTS 版本
2. 运行安装程序，一路 Next 即可
3. 打开 PowerShell 验证：

```powershell
node --version
npm --version
```

## macOS

推荐使用 Homebrew：

```bash
brew install node
```

或使用 nvm：

```bash
curl -o- https://raw.githubusercontent.com/nvm-sh/nvm/v0.40.0/install.sh | bash
nvm install --lts
```

## Linux

```bash
# Ubuntu/Debian
curl -fsSL https://deb.nodesource.com/setup_lts.x | sudo -E bash -
sudo apt-get install -y nodejs

# 或使用 nvm（推荐）
curl -o- https://raw.githubusercontent.com/nvm-sh/nvm/v0.40.0/install.sh | bash
nvm install --lts
```
