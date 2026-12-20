package automation

// StatusWaiting 表示 Run 正在等待人工回答或批准，不计入执行时长。
const StatusWaiting = "waiting"

// Usage 是一个节点的模型用量。CostKnown 为 false 时 CostMicros 只是下限，
// 因为至少有一次调用的模型没有价格。
type Usage struct {
	InputTokens  int64 `json:"inputTokens"`
	OutputTokens int64 `json:"outputTokens"`
	CostMicros   int64 `json:"costMicros"`
	CostKnown    bool  `json:"costKnown"`
}

// Add 返回两份用量之和；任一份费用未知，结果的费用也未知。
func (u Usage) Add(o Usage) Usage {
	return Usage{
		InputTokens:  u.InputTokens + o.InputTokens,
		OutputTokens: u.OutputTokens + o.OutputTokens,
		CostMicros:   u.CostMicros + o.CostMicros,
		CostKnown:    u.CostKnown && o.CostKnown,
	}
}

// TotalUsage 在读取时对节点用量求和；没有任何用量时返回 nil。
func (r Run) TotalUsage() *Usage {
	var total *Usage
	for _, node := range r.Nodes {
		u := node.Usage
		switch {
		case u == nil:
		case total == nil:
			first := *u
			total = &first
		default:
			sum := total.Add(*u)
			total = &sum
		}
	}
	return total
}

// EnvironmentSnapshot 精确读取节点所属环境；缺失时失败，不能借用其他环境。
func (r Run) EnvironmentSnapshot(id string) *RunEnvironment {
	if env, ok := r.Environments[id]; ok {
		return &env
	}
	return nil
}
