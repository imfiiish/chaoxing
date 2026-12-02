package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/imfiiish/chaoxing/cx"
)

const jobsFile = "jobs.json"

// jobsFileData is the on-disk form of the unfinished watch jobs. It lets the
// server resume brushing after a restart instead of losing the queue.
type jobsFileData struct {
	Saved time.Time        `json:"saved"`
	Jobs  []cx.JobSnapshot `json:"jobs"`
}

var (
	jobsSaveMu   sync.Mutex
	jobsLastJSON []byte
)

// RestoreJobs queues the persisted unfinished jobs. Jobs are only started by
// LoginAll once the account login attempt has finished, so a restored job does
// not fail immediately on an expired session.
func (h *Hub) RestoreJobs() {
	data, err := os.ReadFile(jobsFile)
	if os.IsNotExist(err) {
		return
	}
	if err != nil {
		log.Printf("读取 %s 失败，跳过任务恢复: %v", jobsFile, err)
		return
	}
	var stored jobsFileData
	if err := json.Unmarshal(data, &stored); err != nil {
		log.Printf("解析 %s 失败，跳过任务恢复: %v", jobsFile, err)
		return
	}
	byAccount := map[string][]cx.JobSnapshot{}
	for _, snap := range stored.Jobs {
		byAccount[snap.AccountID] = append(byAccount[snap.AccountID], snap)
	}
	total := 0
	for id, snaps := range byAccount {
		a, ok := h.Get(id)
		if !ok {
			log.Printf("恢复任务：账号 %s 已不存在，跳过 %d 个任务", id, len(snaps))
			continue
		}
		// Stored entries are oldest first; keep that order for the queue.
		sort.SliceStable(snaps, func(i, j int) bool {
			return snaps[i].Created.Before(snaps[j].Created)
		})
		total += a.manager.Restore(a.client, snaps)
	}
	if total > 0 {
		log.Printf("已恢复 %d 个未完成任务，登录后继续", total)
	}
}

// resumableJobs returns snapshots that still have work left. Finished jobs
// are history only and are not persisted.
func (h *Hub) resumableJobs() []cx.JobSnapshot {
	var out []cx.JobSnapshot
	for _, a := range h.List() {
		for _, snap := range a.manager.List() {
			if snap.Remaining <= 0 && !snap.Queued {
				continue
			}
			snap.EtaAt = time.Time{}
			if len(snap.Logs) > 200 {
				snap.Logs = snap.Logs[len(snap.Logs)-200:]
			}
			out = append(out, snap)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Created.Before(out[j].Created)
	})
	return out
}

// SaveJobs writes the unfinished jobs to jobs.json. It skips the write when
// nothing changed, so the periodic saver does not churn the disk.
func (h *Hub) SaveJobs() {
	jobs := h.resumableJobs()
	payload, err := json.Marshal(jobs)
	if err != nil {
		log.Printf("序列化任务失败: %v", err)
		return
	}
	jobsSaveMu.Lock()
	defer jobsSaveMu.Unlock()
	if bytes.Equal(payload, jobsLastJSON) {
		return
	}
	data, err := json.MarshalIndent(jobsFileData{Saved: time.Now(), Jobs: jobs}, "", "  ")
	if err != nil {
		log.Printf("序列化任务失败: %v", err)
		return
	}
	tmp := jobsFile + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		log.Printf("写入 %s 失败: %v", jobsFile, err)
		return
	}
	if err := os.Rename(tmp, jobsFile); err != nil {
		log.Printf("保存 %s 失败: %v", jobsFile, err)
		return
	}
	jobsLastJSON = payload
}

// SaveJobsLoop persists job progress periodically and once more on shutdown.
func (h *Hub) SaveJobsLoop(ctx context.Context) {
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			h.SaveJobs()
			return
		case <-t.C:
			h.SaveJobs()
		}
	}
}
