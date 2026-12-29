package storage

import (
	"testing"
)

func BenchmarkAddPoints(b *testing.B) {
	e := NewEntry(1, 2)
	for b.Loop() {
		e.SetLevel(1)
		e.AddPoints(10_000)
	}
}

func BenchmarkLeaderboard(b *testing.B) {
	db := NewDB(b)
	for i := range uint64(20_000) { // half of them in another server
		e := NewEntry(1+i%2, i)
		e.Level = int64(1 + i*7919%50)
		db.points[Key(1+i%2, i)] = e
	}
	b.Run("sorted", func(b *testing.B) {
		for b.Loop() {
			db.SortedGuild(1)
		}
	})
	b.Run("position", func(b *testing.B) {
		for b.Loop() {
			db.RankPosition(1, 10_000)
		}
	})
}
