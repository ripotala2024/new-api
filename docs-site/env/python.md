# Python 环境配置

部分 AI 工具和 SDK 需要 Python 环境。

## Windows

1. 访问 [Python 官网](https://www.python.org/downloads/) 下载最新版本
2. 运行安装程序，**勾选「Add Python to PATH」**
3. 打开 PowerShell 验证：

```powershell
python --version
pip --version
```

## macOS

推荐使用 Homebrew：

```bash
brew install python
```

## Linux

大部分 Linux 发行版已预装 Python。如需安装：

```bash
# Ubuntu/Debian
sudo apt-get install python3 python3-pip

# CentOS/RHEL
sudo yum install python3 python3-pip
```

## 使用 OpenAI SDK

安装 Python SDK：

```bash
pip install openai
```

使用示例：

```python
from openai import OpenAI

client = OpenAI(
    base_url="https://api.lingmiaoai.com/v1",
    api_key="sk-你的Key",
)

response = client.chat.completions.create(
    model="gpt-4o",
    messages=[{"role": "user", "content": "你好"}],
)
print(response.choices[0].message.content)
```

::: tip 大客户专属域名
如果你是大客户用户，请将上述 `base_url` 替换为分配给你的专属域名，详情请参阅[大客户专属服务](/guide/enterprise)。
:::
