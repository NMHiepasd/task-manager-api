package service

import (
	"context"
	"task-manager-api/internal/repository"
)

// fakeStore wraps any repository.Querier to implement repository.Store for unit tests.
type fakeStore struct {
	repository.Querier
	txQuerier  repository.Querier
	withTxErr  error
	txCalls    int
	committed  int
	rolledBack int
}

func newFakeStore(q repository.Querier) *fakeStore {
	return &fakeStore{Querier: q}
}

func (f *fakeStore) WithTx(_ context.Context, fn func(q repository.Querier) error) error {
	f.txCalls++
	if f.withTxErr != nil {
		f.rolledBack++
		return f.withTxErr
	}
	q := f.txQuerier
	if q == nil {
		q = f.Querier
	}
	if err := fn(q); err != nil {
		f.rolledBack++
		return err
	}
	f.committed++
	return nil
}
