package budgetguard

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDecide(t *testing.T) {
	const may, june = "2026-05-01T07:00:00Z", "2026-06-01T07:00:00Z"
	over := notification{BudgetAmount: 85, CostAmount: new(85.2), CostIntervalStart: may}
	under := notification{BudgetAmount: 85, CostAmount: new(3.0), CostIntervalStart: june}

	assert.Equal(t, action{stop: true, setFlag: new(may)}, decide(over, ""))
	assert.Equal(t, action{stop: true}, decide(over, may))
	assert.Equal(t, action{setFlag: new("")}, decide(under, may))
	assert.Equal(t, action{}, decide(under, ""))
	assert.Equal(t, action{}, decide(notification{BudgetAmount: 85, CostAmount: new(50.0), CostIntervalStart: may}, may))

	// A late notification from an older period neither stops nor changes a newer flag.
	assert.Equal(t, action{}, decide(notification{BudgetAmount: 85, CostAmount: new(90.0), CostIntervalStart: may}, june))
	assert.Equal(t, action{}, decide(notification{BudgetAmount: 85, CostAmount: new(3.0), CostIntervalStart: may}, june))
	// The same instant with another offset is the same period.
	assert.Equal(t, action{}, decide(notification{BudgetAmount: 85, CostAmount: new(3.0), CostIntervalStart: "2026-05-01T09:00:00+02:00"}, may))
	assert.Equal(t, action{stop: true, setFlag: new(may)}, decide(notification{BudgetAmount: 85, CostAmount: new(90.0), CostIntervalStart: "2026-05-01T09:00:00+02:00"}, ""))
}

func TestValid(t *testing.T) {
	assert.Equal(t, true, notification{BudgetAmount: 85, CostAmount: new(0.0), CostIntervalStart: "2026-06-01T07:00:00Z"}.valid())
	assert.Equal(t, false, notification{BudgetAmount: 0, CostAmount: new(0.0), CostIntervalStart: "2026-06-01T07:00:00Z"}.valid())
	assert.Equal(t, false, notification{BudgetAmount: 85, CostAmount: new(90.0)}.valid())
	assert.Equal(t, false, notification{BudgetAmount: 85, CostIntervalStart: "2026-06-01T07:00:00Z"}.valid())
}
