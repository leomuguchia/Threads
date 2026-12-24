package body

import (
	"encoding/json"
	"os"

	"threads/internal/memory"
)

func SaveTasks(mem *memory.Store, tasks []Task) error {
	rows := make([]memory.Row, len(tasks))
	for i, x := range tasks {
		b, err := json.Marshal(x)
		if err != nil {
			return err
		}
		rows[i] = memory.Row{ID: x.ID, Role: x.Role, Done: x.Done, Data: string(b)}
	}
	return mem.SaveTasks(rows)
}

// LoadTasks reads the task state, taking over a plan.json left by an older version.
func LoadTasks(mem *memory.Store) (tasks []Task, err error) {
	data, err := mem.Tasks()
	if err != nil {
		return nil, err
	}
	for _, d := range data {
		var x Task
		if err := json.Unmarshal([]byte(d), &x); err != nil {
			return nil, err
		}
		tasks = append(tasks, x)
	}
	if old := mem.Read("plan.json"); old != "" && len(tasks) == 0 {
		if err := json.Unmarshal([]byte(old), &tasks); err != nil {
			return nil, err
		}
		if err := SaveTasks(mem, tasks); err != nil {
			return nil, err
		}
		return tasks, os.Remove(mem.Path("plan.json"))
	}
	return tasks, nil
}
