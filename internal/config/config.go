package config

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config 和 config.yaml 的结构一一对应。
type Config struct {
	Server ServerConfig `yaml:"server"`
	Log    LogConfig    `yaml:"log"`
	MySQL  MySQLConfig  `yaml:"mysql"`
	Redis  RedisConfig  `yaml:"redis"`
	Kafka  KafkaConfig  `yaml:"kafka"`
	ES     ESConfig     `yaml:"es"`
	Auth   AuthConfig   `yaml:"auth"`
	LLM    LLMConfig    `yaml:"llm"`
	Memory MemoryConfig `yaml:"memory"`
	RAG    RAGConfig    `yaml:"rag"`

	PriceScan PriceScanConfig `yaml:"price_scan"`
}

// PriceScanConfig 异常成交价扫描用的大模型：固定直连 DeepSeek。助手改走 AI 网关时，扫描不跟着变。
type PriceScanConfig struct {
	BaseURL string `yaml:"base_url"`
	Model   string `yaml:"model"`
	APIKey  string `yaml:"-"` // 环境变量 LLM_API_KEY，是 DeepSeek 的密钥，不是网关的
}

// RAGConfig 6-3 加的：采购制度问答。制度切块、向量化后存进 ES 的 Index；EmbedAPIKey 为空就不提供查制度的工具。
type RAGConfig struct {
	PolicyFile   string `yaml:"policy_file"`    // 制度文档
	Index        string `yaml:"index"`          // ES 索引名
	MaxRunes     int    `yaml:"max_runes"`      // 切分时一块最多多少字（第 4 章）
	EmbedBaseURL string `yaml:"embed_base_url"` // 向量模型接口（火山方舟）
	EmbedModel   string `yaml:"embed_model"`    // 环境变量 EMBED_MODEL 优先
	Dims         int    `yaml:"dims"`           // 向量维度，建索引和提问必须一样
	// EmbedAPIKey 只从环境变量 EMBED_API_KEY 读
	EmbedAPIKey string `yaml:"-"`
}

// MemoryConfig 6-3 加的：助手的对话存在 Redis，太长了把旧的压成摘要。
type MemoryConfig struct {
	TTL       time.Duration `yaml:"ttl"`        // 对话多久没动就删
	MaxChars  int           `yaml:"max_chars"`  // 存的消息超过这么多字就压缩
	KeepTurns int           `yaml:"keep_turns"` // 压缩时原样留下最近几轮
}

// LLMConfig 6-2 加的：采购助手调的大模型（OpenAI 兼容接口）。APIKey 为空助手就不可用，其他功能不受影响。
type LLMConfig struct {
	BaseURL  string `yaml:"base_url"`
	Model    string `yaml:"model"`
	MaxSteps int    `yaml:"max_steps"` // Agent 循环最多转几轮（第 7 章）
	// Gateway：BaseURL 是 AI 网关（按用户计 token、管配额）时为 true，请求会带上用户名；这时 APIKey 填网关发的应用密钥
	Gateway bool `yaml:"gateway"`
	// APIKey 和 JWT 密钥一样只从环境变量 LLM_API_KEY 读，不写进 yaml、不进仓库
	APIKey string `yaml:"-"`
}

// KafkaConfig 4-8 加的。Brokers 为空就不启动投递程序和消费者：审批照样成功，消息留在本地消息表里。
type KafkaConfig struct {
	Brokers []string `yaml:"brokers"`
	Group   string   `yaml:"group"` // 生成待下单的消费者组
}

// ESConfig 4-9 加的。物料搜索走 ES；Addr 为空就只用 MySQL LIKE。
type ESConfig struct {
	Addr  string `yaml:"addr"`
	Index string `yaml:"index"` // 物料索引名
	Group string `yaml:"group"` // 把物料变更同步到 ES 的消费者组
}

type RedisConfig struct {
	Addr    string        `yaml:"addr"`
	TTL     time.Duration `yaml:"ttl"`      // 主数据缓存多久过期
	NullTTL time.Duration `yaml:"null_ttl"` // "不存在"这个结果缓存多久（防穿透），比 TTL 短
}

type AuthConfig struct {
	// Secret 是签 JWT 的密钥，只从环境变量 JWT_SECRET 读，yaml 里不写（`yaml:"-"` 表示解析时跳过这个字段）
	Secret   string        `yaml:"-"`
	TokenTTL time.Duration `yaml:"token_ttl"` // token 多久过期
}

type ServerConfig struct {
	Port int    `yaml:"port"`
	Mode string `yaml:"mode"`
}

type LogConfig struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

type MySQLConfig struct {
	DSN             string        `yaml:"dsn"`
	MaxOpenConns    int           `yaml:"max_open_conns"`
	MaxIdleConns    int           `yaml:"max_idle_conns"`
	ConnMaxLifetime time.Duration `yaml:"conn_max_lifetime"` // yaml 里写 "1h"、"30m"，yaml.v3 会解析成 time.Duration
	SlowThreshold   time.Duration `yaml:"slow_threshold"`
	SQLLog          bool          `yaml:"sql_log"`
}

// defaults 返回默认配置。配置文件里没写的项保持这里的值。
func defaults() Config {
	return Config{
		Server: ServerConfig{Port: 8080, Mode: "debug"},
		Log:    LogConfig{Level: "info", Format: "text"},
		MySQL: MySQLConfig{
			MaxOpenConns:    20,
			MaxIdleConns:    10,
			ConnMaxLifetime: time.Hour,
			SlowThreshold:   200 * time.Millisecond,
		},
		Redis:  RedisConfig{Addr: "127.0.0.1:6380", TTL: 10 * time.Minute, NullTTL: time.Minute},
		Kafka:  KafkaConfig{Group: "po-generator"},
		ES:     ESConfig{Index: "material", Group: "es-sync"},
		Auth:   AuthConfig{TokenTTL: 2 * time.Hour},
		LLM:    LLMConfig{BaseURL: "https://api.deepseek.com", Model: "deepseek-flash", MaxSteps: 6},
		Memory: MemoryConfig{TTL: 7 * 24 * time.Hour, MaxChars: 6000, KeepTurns: 3},
		RAG: RAGConfig{PolicyFile: "docs/policy/procurement_policy.md", Index: "policy_chunk", MaxRunes: 150,
			EmbedBaseURL: "https://ark.cn-beijing.volces.com/api/v3", EmbedModel: "doubao-embedding-vision-251215", Dims: 1024},
		PriceScan: PriceScanConfig{BaseURL: "https://api.deepseek.com", Model: "deepseek-flash"},
	}
}

// Load 按"默认值 → 文件 → 环境变量"的顺序得到最终配置，然后校验。
func Load(path string) (*Config, error) {
	cfg := defaults()

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取配置文件 %s: %w", path, err)
	}
	// 往已经填了默认值的结构体里解析：文件里有的字段覆盖，没有的保持默认
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("解析配置文件 %s: %w", path, err)
	}

	overrideFromEnv(&cfg)

	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("配置不合法: %w", err)
	}
	return &cfg, nil
}

// overrideFromEnv：部署时不改文件，用环境变量覆盖（P1-9 的 compose 里 MySQL 地址就不是 127.0.0.1:3307）
func overrideFromEnv(cfg *Config) {
	if v := os.Getenv("MYSQL_DSN"); v != "" {
		cfg.MySQL.DSN = v
	}
	if v := os.Getenv("REDIS_ADDR"); v != "" {
		cfg.Redis.Addr = v
	}
	// 4-10：在 compose 里跑时，中间件地址是服务名（kafka:9092、http://elasticsearch:9200），不是 127.0.0.1
	if v := os.Getenv("KAFKA_BROKERS"); v != "" {
		cfg.Kafka.Brokers = strings.Split(v, ",") // 多个用逗号隔开
	}
	if v := os.Getenv("ES_ADDR"); v != "" {
		cfg.ES.Addr = v
	}
	if v := os.Getenv("LOG_LEVEL"); v != "" {
		cfg.Log.Level = v
	}
	cfg.LLM.APIKey = os.Getenv("LLM_API_KEY")
	cfg.PriceScan.APIKey = cfg.LLM.APIKey           // 要在下面改走网关之前取
	if v := os.Getenv("LLM_GATEWAY_URL"); v != "" { // 设了就改走 AI 网关，不设就和原来一样直连
		cfg.LLM.BaseURL, cfg.LLM.APIKey, cfg.LLM.Gateway = v, os.Getenv("LLM_GATEWAY_KEY"), true
	}
	cfg.RAG.EmbedAPIKey = os.Getenv("EMBED_API_KEY")
	if v := os.Getenv("EMBED_MODEL"); v != "" {
		cfg.RAG.EmbedModel = v
	}
	cfg.Auth.Secret = os.Getenv("JWT_SECRET")
	// 本地开发没设 JWT_SECRET 时用固定的开发密钥，省得每次都设；release 模式不给默认值，validate 会报错
	if cfg.Auth.Secret == "" && cfg.Server.Mode != "release" {
		cfg.Auth.Secret = devJWTSecret
	}
}

// devJWTSecret 只用于本地开发。谁拿到密钥谁就能伪造任何人的 token，所以线上必须用环境变量传一个随机的长串
const devJWTSecret = "dev-only-secret-do-not-use-in-production"

// validate 只检查"填错了程序一定跑不起来"的项，启动时就失败，比跑到一半才报错好查
func (c *Config) validate() error {
	var errs []error
	if c.Server.Port <= 0 || c.Server.Port > 65535 {
		errs = append(errs, fmt.Errorf("server.port 应在 1-65535，实际 %d", c.Server.Port))
	}
	if c.MySQL.DSN == "" {
		errs = append(errs, errors.New("mysql.dsn 为空"))
	}
	if c.Auth.Secret == "" {
		errs = append(errs, errors.New("环境变量 JWT_SECRET 为空（release 模式必须设置）"))
	}
	if c.Log.Format != "text" && c.Log.Format != "json" {
		errs = append(errs, fmt.Errorf("log.format 只能是 text 或 json，实际 %q", c.Log.Format))
	}
	// errors.Join 把多个错误合成一个，一次把所有问题都报出来；errs 为空时返回 nil
	return errors.Join(errs...)
}
