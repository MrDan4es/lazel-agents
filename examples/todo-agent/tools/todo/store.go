package todo

import (
	"fmt"
	"sync"
)

const defaultMaxItems = 100

// store is the in-memory todo storage shared by Todo tool methods.
type store struct {
	mu       sync.Mutex
	nextID   int
	maxItems int
	tasks    []Task
}

func newStore(maxItems int) *store {
	if maxItems <= 0 {
		maxItems = defaultMaxItems
	}
	return &store{maxItems: maxItems}
}

func (s *store) add(title string) (Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.tasks) >= s.maxItems {
		return Task{}, fmt.Errorf("todo list is full (max %d items)", s.maxItems)
	}
	s.nextID++
	task := Task{ID: fmt.Sprintf("t%d", s.nextID), Title: title}
	s.tasks = append(s.tasks, task)
	return task, nil
}

func (s *store) list() []Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Task, len(s.tasks))
	copy(out, s.tasks)
	return out
}

func (s *store) done(id string) (Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.tasks {
		if s.tasks[i].ID == id {
			s.tasks[i].Done = true
			return s.tasks[i], nil
		}
	}
	return Task{}, fmt.Errorf("task %q not found", id)
}

func (s *store) delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.tasks {
		if s.tasks[i].ID == id {
			s.tasks = append(s.tasks[:i], s.tasks[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("task %q not found", id)
}
