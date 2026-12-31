//go:build !darwin

package config

func (w *Watcher) watchLoop() {
	w.watchLoopPoll()
}
