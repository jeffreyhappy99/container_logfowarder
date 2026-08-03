//go:build ignore

package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
)

type topic struct {
	primary    string
	paraphrase []string
}

type pair struct {
	TextA   string `json:"text_a"`
	TextB   string `json:"text_b"`
	Similar bool   `json:"similar"`
}

var topics = []topic{
	{"database connection timed out on %s", []string{"could not connect to database on %s before timeout", "database server %s did not respond in time", "connection deadline exceeded for database %s", "timed out while opening database connection to %s", "database %s is unreachable due to connection timeout"}},
	{"payment request failed for %s", []string{"unable to process payment request for %s", "payment processing was unsuccessful for %s", "transaction %s could not be completed", "failed to submit charge for %s", "payment operation for %s ended with an error"}},
	{"disk usage exceeded limit on %s", []string{"filesystem on %s is almost full", "available disk space is critically low on %s", "storage capacity threshold breached on %s", "disk on %s has exceeded its usage quota", "insufficient free storage remaining on %s"}},
	{"user authentication failed for %s", []string{"login credentials were rejected for %s", "unable to authenticate user %s", "sign in attempt denied for %s", "identity verification failed for %s", "invalid credentials supplied by %s"}},
	{"API rate limit exceeded by %s", []string{"too many API requests received from %s", "request quota exhausted for client %s", "API calls from %s are being throttled", "client %s exceeded the allowed request rate", "traffic limit reached for API consumer %s"}},
	{"message queue is full on %s", []string{"no capacity remains in the queue on %s", "queue overflow detected on %s", "cannot enqueue message because %s queue reached capacity", "message backlog filled the queue on %s", "queue on %s has no free slots"}},
	{"container crashed on %s", []string{"container process terminated unexpectedly on %s", "runtime reported an unexpected container exit on %s", "container on %s stopped because of a fatal error", "abnormal container termination detected on %s", "container workload failed and exited on %s"}},
	{"TLS certificate expired for %s", []string{"certificate for %s is no longer valid", "expired TLS credential detected on %s", "secure connection rejected due to expired certificate for %s", "certificate validity period ended for %s", "TLS handshake failed because %s certificate has expired"}},
	{"DNS lookup failed for %s", []string{"unable to resolve hostname %s", "name resolution returned an error for %s", "DNS resolver could not find %s", "host %s could not be resolved", "domain lookup for %s was unsuccessful"}},
	{"memory usage is critical on %s", []string{"available memory is nearly exhausted on %s", "RAM utilization crossed the critical threshold on %s", "system %s is running out of memory", "memory pressure is dangerously high on %s", "insufficient free memory detected on %s"}},
	{"service health check failed on %s", []string{"service on %s did not pass its health probe", "unhealthy service instance detected on %s", "health endpoint returned failure for %s", "readiness check was unsuccessful on %s", "service %s is reporting an unhealthy status"}},
	{"file permission denied on %s", []string{"access to file was refused on %s", "operation failed because file permissions are insufficient on %s", "not authorized to open file on %s", "filesystem access denied on %s", "permission check prevented file access on %s"}},
	{"cache miss rate is high on %s", []string{"cache hit ratio dropped significantly on %s", "excessive cache misses observed on %s", "cache efficiency is poor on %s", "most lookups are missing the cache on %s", "cache miss threshold exceeded on %s"}},
	{"worker thread deadlock detected on %s", []string{"worker threads are stuck waiting on each other on %s", "deadlock has blocked processing on %s", "cyclic lock dependency detected among workers on %s", "worker execution froze due to lock contention on %s", "threads cannot progress because of a deadlock on %s"}},
	{"backup job failed on %s", []string{"scheduled backup did not complete on %s", "unable to create backup for %s", "backup operation ended unsuccessfully on %s", "data protection job reported failure on %s", "backup task aborted with an error on %s"}},
	{"replication lag is too high on %s", []string{"replica on %s is far behind the primary", "replication delay exceeded threshold on %s", "secondary database %s is not caught up", "data replication is significantly delayed on %s", "replica synchronization lag detected on %s"}},
	{"HTTP request returned server error on %s", []string{"endpoint %s responded with a 5xx status", "server-side HTTP failure received from %s", "request to %s failed because of an internal server error", "remote service %s returned an unsuccessful server response", "HTTP call to %s produced a server error"}},
	{"network packet loss detected on %s", []string{"connection to %s is dropping packets", "high packet loss observed for network path %s", "network traffic to %s is being lost", "unreliable link with dropped packets detected on %s", "packet delivery failures exceeded threshold on %s"}},
	{"configuration reload failed on %s", []string{"service on %s could not apply the new configuration", "unable to reload settings on %s", "configuration update was rejected by %s", "hot reload of config ended with an error on %s", "new settings failed to activate on %s"}},
	{"job execution deadline exceeded on %s", []string{"scheduled task on %s did not finish before timeout", "job on %s ran longer than its allowed duration", "execution timeout was reached by task %s", "task %s was cancelled after exceeding its deadline", "job processing timed out on %s"}},
}

var resources = []string{"api-01", "api-02", "db-primary", "db-replica", "worker-01", "worker-02", "node-east", "node-west", "service-a", "service-b"}

func main() {
	output, err := os.Create("pairs.example.jsonl")
	if err != nil {
		panic(err)
	}
	defer output.Close()
	writer := bufio.NewWriter(output)
	defer writer.Flush()
	encoder := json.NewEncoder(writer)

	for topicIndex, item := range topics {
		for sample := 0; sample < 25; sample++ {
			resource := resources[(topicIndex+sample)%len(resources)]
			mustEncode(encoder, pair{
				TextA:   fmt.Sprintf(item.primary, resource),
				TextB:   fmt.Sprintf(item.paraphrase[sample%len(item.paraphrase)], resource),
				Similar: true,
			})
		}
	}

	for topicIndex, item := range topics {
		for sample := 0; sample < 25; sample++ {
			other := topics[(topicIndex+1+sample%(len(topics)-1))%len(topics)]
			resourceA := resources[(topicIndex+sample)%len(resources)]
			resourceB := resources[(topicIndex+sample+3)%len(resources)]
			mustEncode(encoder, pair{
				TextA:   fmt.Sprintf(item.primary, resourceA),
				TextB:   fmt.Sprintf(other.paraphrase[sample%len(other.paraphrase)], resourceB),
				Similar: false,
			})
		}
	}
}

func mustEncode(encoder *json.Encoder, value pair) {
	if err := encoder.Encode(value); err != nil {
		panic(err)
	}
}
