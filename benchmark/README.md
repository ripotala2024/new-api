# benchmark — Token 压测小应用

对接入 new-api 的指定模型进行持续高强度 token 压测。

## 快速开始

```bash
# 编译
go build -o benchmark ./benchmark/cmd/benchmark

# 准备配置
cp benchmark/config.example.yaml benchmark/config.yaml
cp benchmark/.env.example benchmark/.env

# 启动
./benchmark run --config ./benchmark/config.yaml
# 浏览器打开 http://localhost:8765
```

详细设计见 `docs/superpowers/specs/2026-05-27-benchmark-token-stress-design.md`。
