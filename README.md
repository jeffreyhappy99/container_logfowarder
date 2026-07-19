# logfowarder

## 用 containerd 驗證 logreader

這個專案的 `logreader.go` 是 containerd runtime v2 binary logger。你可以用
`test-log-emitter` 這個測試 image，把 host 上的 log 檔 mount 進 container，
再讓 container 把 log 內容寫到 stdout，驗證 `logreader` 是否真的讀得到。

重點流程：

1. build `logreader`
2. build 測試用 `log-emitter` image
3. 用 `ctr run --log-uri binary-v2://...` 啟動 container
4. 從 host append log，觀察 `logreader` 輸出

### Build logreader

```bash
cd logfowarder
go build -o ../bin/logreader .
cd ..
```

注意：`--log-uri` 指到的 binary 是由 containerd daemon 啟動，所以路徑必須是
containerd 所在環境看得到的絕對路徑。如果你的 containerd 跑在 Linux VM 裡，
`bin/logreader` 也要放到那台 VM 裡，而且要 build 成 Linux binary。

### Build 測試 image

如果你有 nerdctl：

```bash
nerdctl build -t log-emitter:local ./test-log-emitter
```

如果是先用 Docker build，再匯入 containerd：

```bash
docker build -t log-emitter:local ./test-log-emitter
docker save log-emitter:local | ctr images import -
```

### 用 containerd 跑測試 container

先準備一個 host log 檔：

```bash
mkdir -p /tmp/logreader-test
printf '[Sun Jul 19 12:00:00 2026] [info] first line\n' > /tmp/logreader-test/app.log
```

用 containerd 啟動 container，並把 stdout/stderr 交給 `logreader`：

```bash
ctr run --rm \
  --log-uri binary-v2:///absolute/path/to/container_logfowarder/bin/logreader \
  --mount type=bind,src=/tmp/logreader-test/app.log,dst=/logs/app.log,options=rbind:ro \
  log-emitter:local \
  log-emitter-test
```

開另一個 terminal，在 host 追加 log：

```bash
printf '[Sun Jul 19 12:00:01 2026] [error] hello from host log\n' >> /tmp/logreader-test/app.log
```

如果有接成功，`logreader` 會印出類似：

```text
time=2026-07-19T12:00:01Z level=error message=hello from host log raw="[Sun Jul 19 12:00:01 2026] [error] hello from host log"
```

也可以 mount 整個 log 目錄：

```bash
ctr run --rm \
  --log-uri binary-v2:///absolute/path/to/container_logfowarder/bin/logreader \
  --mount type=bind,src=/tmp/logreader-test,dst=/logs,options=rbind:ro \
  log-emitter:local \
  log-emitter-test
```
