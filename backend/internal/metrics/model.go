package metrics

type (
	// HostMetricSample is one host reading; rates are nil when there was no earlier reading to diff against.
	HostMetricSample struct {
		NetRxRate   *float64 `gorm:"column:net_rx_rate"`
		NetTxRate   *float64 `gorm:"column:net_tx_rate"`
		SampledAt   int64    `gorm:"column:sampled_at;primaryKey;autoIncrement:false"`
		CPUPercent  float64  `gorm:"column:cpu_percent"`
		Load1       float64  `gorm:"column:load1"`
		Load5       float64  `gorm:"column:load5"`
		Load15      float64  `gorm:"column:load15"`
		MemoryUsed  uint64   `gorm:"column:memory_used"`
		MemoryTotal uint64   `gorm:"column:memory_total"`
		DiskUsed    uint64   `gorm:"column:disk_used"`
		DiskTotal   uint64   `gorm:"column:disk_total"`
	}

	// ContainerMetricSample is one container reading; containers sampled in the same tick share SampledAt.
	ContainerMetricSample struct {
		ProjectID      *string  `gorm:"column:project_id"`
		NetRxRate      *float64 `gorm:"column:net_rx_rate"`
		NetTxRate      *float64 `gorm:"column:net_tx_rate"`
		BlockReadRate  *float64 `gorm:"column:block_read_rate"`
		BlockWriteRate *float64 `gorm:"column:block_write_rate"`
		ContainerID    string   `gorm:"column:container_id;primaryKey"`
		ContainerName  string   `gorm:"column:container_name"`
		SampledAt      int64    `gorm:"column:sampled_at;primaryKey;autoIncrement:false"`
		CPUPercent     float64  `gorm:"column:cpu_percent"`
		MemoryUsed     uint64   `gorm:"column:memory_used"`
		MemoryLimit    uint64   `gorm:"column:memory_limit"`
	}
)

func (HostMetricSample) TableName() string {
	return "host_metric_samples"
}

func (ContainerMetricSample) TableName() string {
	return "container_metric_samples"
}
