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

## Strategy policy

`strategy.go` 支援五種策略：

- `accept_all`：全部接收。
- `deduplicate`：完全相同的 raw log 不進 queue。
- `drop_by_level`：依照 log level 丟棄，預設丟 `debug` 和 `info`。
- `semantic_duplicate`：用 cosine similarity 判斷語意相似後丟棄。現在先用 token vector，之後可以替換成 sentence embedding。
- `ttl`：判斷 log timestamp 是否超過 TTL，太舊就不進 queue。

沒有設定 policy JSON 時，預設策略是：

- queue usage `< 50%`：`accept_all`
- queue usage `50% - 70%`：`deduplicate`
- queue usage `>= 70%`：`drop_by_level`、`ttl`、`semantic_duplicate`

如果 policy server 有給 JSON，可以用 `LOGREADER_POLICY_PATH` 指定：

```bash
LOGREADER_POLICY_PATH=/absolute/path/to/policy.json ./bin/logreader
```

範例可以看 [policy.example.json](logfowarder/policy.example.json)：

```json
{
  "ranges": [
    {
      "min_usage": 0,
      "max_usage": 0.6,
      "strategies": ["accept_all"]
    },
    {
      "min_usage": 0.6,
      "max_usage": 0.8,
      "strategies": ["deduplicate"]
    },
    {
      "min_usage": 0.8,
      "max_usage": 1.1,
      "strategies": ["drop_by_level", "ttl", "semantic_duplicate"]
    }
  ],
  "drop_levels": ["debug", "info"],
  "ttl": "5m",
  "duplicate_window": "10m",
  "semantic_similarity_threshold": 0.92,
  "semantic_history_size": 100
}
```

## Sender（TCP socket）

設定 receiver address 後，sender 會依 FIFO 從 queue 送出 log。每筆原始 log
以換行字元 `\n` 分隔，並透過同一條 TCP 長連線依序送出。連線或寫入失敗會以
exponential backoff 重新連線並重試。

```bash
LOG_SENDER_ADDRESS=receiver.example.com:9000 \
LOG_SENDER_RATE=250 \
./bin/logreader
```

- `LOG_SENDER_ADDRESS`：receiver 的 `host:port`；未設定時 sender 不啟用。
- `LOG_SENDER_RATE`：每秒最多傳送筆數，預設為 `250`。

socket stream 範例：

```text
[Sun Dec 04 04:51:18 2005] [error] connection failed
```
