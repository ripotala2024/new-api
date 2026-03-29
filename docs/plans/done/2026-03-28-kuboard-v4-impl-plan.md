# Kuboard v4 部署实施计划

基于设计文档: `docs/plans/2026-03-28-kuboard-v4-design.md`

## 步骤总览

1. 新建 `deploy/k3s/kuboard.yaml` — Kuboard 完整 manifests
2. 修改 `deploy/k3d/kustomization.yaml` — 引入 kuboard 资源
3. 修改 `deploy/k3d/k3d-config.yaml` — 添加 30080 端口映射
4. 修改 `deploy/k3d/patches/service-nodeport.yaml` — 添加 kuboard NodePort
5. 修改 `deploy/k3d/patches/dev-resources.yaml` — 添加 kuboard 资源限制
6. 验证 — 重建 k3d 集群并部署

---

## 步骤 1: 新建 `deploy/k3s/kuboard.yaml`

创建包含以下资源的 YAML 文件：

### 1.1 ServiceAccount
```yaml
apiVersion: v1
kind: ServiceAccount
metadata:
  name: kuboard
  namespace: new-api
```

### 1.2 ClusterRole
```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: kuboard-role
rules:
  - apiGroups: ["*"]
    resources: ["*"]
    verbs: ["*"]
  - nonResourceURLs: ["*"]
    verbs: ["*"]
```

> Kuboard 需要完整的集群管理权限才能正常工作（查看/编辑所有资源类型）。

### 1.3 ClusterRoleBinding
```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: kuboard-role-binding
subjects:
  - kind: ServiceAccount
    name: kuboard
    namespace: new-api
roleRef:
  kind: ClusterRole
  name: kuboard-role
  apiGroup: rbac.authorization.k8s.io
```

### 1.4 Deployment
```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: kuboard
  namespace: new-api
spec:
  replicas: 1
  selector:
    matchLabels:
      app: kuboard
  template:
    metadata:
      labels:
        app: kuboard
    spec:
      serviceAccountName: kuboard
      containers:
        - name: kuboard
          image: eipwork/kuboard:v4
          ports:
            - containerPort: 80
          volumeMounts:
            - name: kuboard-data
              mountPath: /data
          readinessProbe:
            httpGet:
              path: /
              port: 80
            initialDelaySeconds: 15
            periodSeconds: 10
          livenessProbe:
            httpGet:
              path: /
              port: 80
            initialDelaySeconds: 30
            periodSeconds: 30
      volumes:
        - name: kuboard-data
          hostPath:
            path: /kuboard-data
            type: DirectoryOrCreate
```

### 1.5 Service (ClusterIP)
```yaml
apiVersion: v1
kind: Service
metadata:
  name: kuboard
  namespace: new-api
spec:
  selector:
    app: kuboard
  ports:
    - port: 80
      targetPort: 80
  type: ClusterIP
```

---

## 步骤 2: 修改 `deploy/k3d/kustomization.yaml`

在 `resources` 列表中添加:
```yaml
  - ../k3s/kuboard.yaml
```

---

## 步骤 3: 修改 `deploy/k3d/k3d-config.yaml`

在 `ports` 列表中添加:
```yaml
  - port: 30080:30080
    nodeFilters: [loadbalancer]
```

> 注意: 修改 k3d-config 后需要重建集群才能生效。

---

## 步骤 4: 修改 `deploy/k3d/patches/service-nodeport.yaml`

追加 kuboard 的 NodePort patch:
```yaml
---
apiVersion: v1
kind: Service
metadata:
  name: kuboard
  namespace: new-api
spec:
  type: NodePort
  ports:
    - port: 80
      targetPort: 80
      nodePort: 30080
```

---

## 步骤 5: 修改 `deploy/k3d/patches/dev-resources.yaml`

追加 kuboard 的资源限制:
```yaml
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: kuboard
  namespace: new-api
spec:
  replicas: 1
  template:
    spec:
      containers:
        - name: kuboard
          resources:
            requests:
              cpu: 100m
              memory: 128Mi
            limits:
              cpu: 500m
              memory: 512Mi
```

---

## 步骤 6: 验证

```bash
# 1. 重建 k3d 集群（端口映射变更需要重建）
k3d cluster delete new-api-dev
k3d cluster create --config deploy/k3d/k3d-config.yaml

# 2. 部署所有服务
kubectl apply -k deploy/k3d/

# 3. 等待 kuboard 就绪
kubectl -n new-api rollout status deployment/kuboard

# 4. 访问 Kuboard
# 浏览器打开 http://localhost:30080
# 首次访问设置管理员密码
```

---

## 回滚方案

如需回滚，删除 kuboard 相关资源即可：
```bash
kubectl -n new-api delete deployment kuboard
kubectl -n new-api delete service kuboard
kubectl delete clusterrole kuboard-role
kubectl delete clusterrolebinding kuboard-role-binding
```
然后从 kustomization.yaml、k3d-config.yaml、patches 中移除 kuboard 相关内容。
