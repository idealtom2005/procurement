// Package app 把各层组装成一个 HTTP 处理器。server 和 demo 都调它，保证演示跑的就是真实的那套路由和中间件。
package app

import (
	"context"
	"procurement/internal/agent"
	"procurement/internal/llm"
	"procurement/internal/memory"
	"procurement/internal/rag"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"procurement/internal/config"
	"procurement/internal/handler"
	"procurement/internal/middleware"
	"procurement/internal/model"
	"procurement/internal/mq"
	"procurement/internal/repository"
	"procurement/internal/router"
	"procurement/internal/search"
	"procurement/internal/service"
)

// Option 改 New 的默认组装，只给实验程序用（mqdemo 换掉"批准以后要做的事"）。
// 写法和 4-2 的 scope 一样：Option 是一个函数，New 依次调用它们去改 options。
type Option func(*options)

type options struct {
	onApproved func(poSvc *service.POService) service.ApprovedHook
	searchMode string
}

// WithSearchMode 物料搜索用哪种做法：like = MySQL LIKE（4-9 改前），es = Elasticsearch（默认）。只给 esdemo 对比用。
func WithSearchMode(mode string) Option {
	return func(o *options) { o.searchMode = mode }
}

// WithOnApproved 换掉批准以后要做的事。传进来的函数拿到组装好的 POService，返回钩子。
func WithOnApproved(f func(poSvc *service.POService) service.ApprovedHook) Option {
	return func(o *options) { o.onApproved = f }
}

// SyncGenerate 批准以后在审批事务里直接生成待下单：生成失败，审批也失败（4-8 改前的做法，只留给 mqdemo 对比）。
func SyncGenerate(poSvc *service.POService) service.ApprovedHook {
	return func(ctx context.Context, tx *gorm.DB, pr *model.PurchaseRequest) error {
		return poSvc.GeneratePending(ctx, tx, pr.ID)
	}
}

// SaveApprovedEvent 批准以后在审批事务里只往本地消息表插一条 pr.approved（4-8 改后，默认）。
// 生成待下单交给 Kafka 的消费者，在事务外面做，失败了不影响审批。key 用申请 id。
func SaveApprovedEvent(_ *service.POService) service.ApprovedHook {
	return func(ctx context.Context, tx *gorm.DB, pr *model.PurchaseRequest) error {
		return mq.Save(ctx, tx, mq.TopicPRApproved, strconv.FormatUint(pr.ID, 10), mq.PRApproved{PRID: pr.ID})
	}
}

// New 从底层往上构造，每一层只依赖它下面那一层：repository → service → handler → router。
// opts ...Option 是可变参数（4-2 第一次见）：不传就是正常的组装。
func New(cfg *config.Config, gdb *gorm.DB, opts ...Option) *gin.Engine {
	o := options{onApproved: SaveApprovedEvent}
	for _, opt := range opts {
		opt(&o)
	}
	// 物料搜索：配了 ES 就走 ES（4-9）；esdemo -mode like 时不给 ES，只用 LIKE
	var es *search.Client
	if cfg.ES.Addr != "" && o.searchMode != "like" {
		es = search.New(cfg.ES.Addr, cfg.ES.Index)
	}
	secret := []byte(cfg.Auth.Secret)

	userRepo := repository.NewUserRepository(gdb)
	prRepo := repository.NewPRRepository(gdb)
	poRepo := repository.NewPORepository(gdb)
	materialRepo := repository.NewMaterialRepository(gdb)
	supplierRepo := repository.NewSupplierRepository(gdb)
	quoteRepo := repository.NewQuoteRepository(gdb)

	authSvc := service.NewAuthService(userRepo, secret, cfg.Auth.TokenTTL)
	prSvc := service.NewPRService(gdb, prRepo, materialRepo, quoteRepo)
	poSvc := service.NewPOService(gdb, prRepo, poRepo, materialRepo, supplierRepo, quoteRepo)
	prSvc.SetOnApproved(o.onApproved(poSvc))
	// go-redis 的客户端第一次用到时才建连接，这里不会连 Redis
	// 缓存只是加速：Redis 慢了或挂了要快速失败、改查数据库，所以超时设短、不重试
	// （默认连不上要重试 5 次、命令再重试 3 次，实测 Redis 挂掉后每个请求 244ms）
	rdb := redis.NewClient(&redis.Options{
		Addr:          cfg.Redis.Addr,
		DialTimeout:   100 * time.Millisecond,
		ReadTimeout:   100 * time.Millisecond,
		WriteTimeout:  100 * time.Millisecond,
		DialerRetries: 1,
		MaxRetries:    -1, // -1 才是不重试，0 表示用默认的 3 次
	})
	supplierSvc := service.NewSupplierService(supplierRepo, rdb, cfg.Redis.TTL, cfg.Redis.NullTTL)

	materialSvc := service.NewMaterialService(gdb, materialRepo, es)
	quoteSvc := service.NewQuoteService(quoteRepo, userRepo, materialRepo)
	// 采购助手（6-2）：工具直接复用上面的 service；没配 key 就是 nil，接口返回 503
	var assistant *agent.Agent
	llmClient := llm.New(cfg.LLM.BaseURL, cfg.LLM.APIKey, cfg.LLM.Model)
	if cfg.LLM.Gateway {
		llmClient.ViaGateway()
	}
	if cfg.LLM.APIKey != "" {
		deps := agent.Deps{Materials: materialSvc, Quotes: quoteSvc, PRs: prSvc}
		// 6-3：配了向量模型的 key 和 ES，才提供查制度的工具（索引用 go run ./cmd/ragindex 建）
		if cfg.RAG.EmbedAPIKey != "" && cfg.ES.Addr != "" {
			emb := rag.NewEmbedder(cfg.RAG.EmbedBaseURL, cfg.RAG.EmbedAPIKey, cfg.RAG.EmbedModel, cfg.RAG.Dims)
			deps.Policy = rag.NewRetriever(rag.NewStore(cfg.ES.Addr, cfg.RAG.Index, cfg.RAG.Dims), emb)
		}
		tools := agent.NewTools(deps)
		assistant = agent.New(llmClient, tools, cfg.LLM.MaxSteps)
	}
	// 6-3：助手的记忆。对话用的 Redis 和缓存是同一个（超时设得短，记忆读失败就直接报错，不影响别的功能）
	convStore := memory.NewStore(rdb, cfg.Memory.TTL)
	compactor := memory.NewCompactor(llmClient, cfg.Memory.MaxChars, cfg.Memory.KeepTurns)

	// 异常成交价扫描：自己一个客户端，固定直连 DeepSeek（上面的 llmClient 可能走网关，用户还能换模型）
	scanSvc := service.NewPriceScanService(repository.NewPriceScanRepository(gdb), userRepo, nil, rdb)
	if c := cfg.PriceScan; c.APIKey != "" {
		scanSvc = service.NewPriceScanService(repository.NewPriceScanRepository(gdb), userRepo, llm.New(c.BaseURL, c.APIKey, c.Model), rdb)
	}

	// 幂等键留 24 小时：覆盖连点、网络重试、用户隔天刷新页面再点
	idem := middleware.Idempotent(rdb, 24*time.Hour)

	return router.New(cfg.Server.Mode, secret, idem, router.Handlers{
		Health:    handler.NewHealthHandler(gdb),
		Auth:      handler.NewAuthHandler(authSvc),
		PR:        handler.NewPRHandler(prSvc),
		PO:        handler.NewPOHandler(poSvc),
		Supplier:  handler.NewSupplierHandler(supplierSvc),
		Material:  handler.NewMaterialHandler(materialSvc),
		User:      handler.NewUserHandler(service.NewUserService(userRepo)),
		Dashboard: handler.NewDashboardHandler(service.NewDashboardService(repository.NewDashboardRepository(gdb))),
		Quote:     handler.NewQuoteHandler(quoteSvc),
		Assistant: handler.NewAssistantHandler(llmClient, assistant, convStore, compactor, userRepo),
		PriceScan: handler.NewPriceScanHandler(scanSvc),
	})
}

// Background 后台程序：投递程序把本地消息表发到 Kafka（4-8）；每个下游一个消费者组：
//   - po-generator 收 pr.approved，生成待下单（4-8）
//   - es-sync 收 material.changed，把物料同步到 ES（4-9；没配 ES 就不起）
//
// 现在和 HTTP 服务跑在同一个进程里（cmd/server 各起一个 goroutine），量大了可以拆成单独的进程。
func Background(cfg *config.Config, gdb *gorm.DB) (*mq.Relay, []*mq.Consumer) {
	poSvc := service.NewPOService(gdb, repository.NewPRRepository(gdb), repository.NewPORepository(gdb),
		repository.NewMaterialRepository(gdb), repository.NewSupplierRepository(gdb), repository.NewQuoteRepository(gdb))
	relay := mq.NewRelay(gdb, mq.NewWriter(cfg.Kafka.Brokers))
	consumer := mq.NewConsumer(cfg.Kafka.Brokers, cfg.Kafka.Group, mq.TopicPRApproved,
		mq.PRApprovedHandler(poSvc.GeneratePending))
	consumers := []*mq.Consumer{consumer}
	if cfg.ES.Addr != "" {
		matSvc := service.NewMaterialService(gdb, repository.NewMaterialRepository(gdb), search.New(cfg.ES.Addr, cfg.ES.Index))
		consumers = append(consumers, mq.NewConsumer(cfg.Kafka.Brokers, cfg.ES.Group, mq.TopicMaterialChanged,
			mq.MaterialChangedHandler(matSvc.SyncToES)))
	}
	return relay, consumers
}
