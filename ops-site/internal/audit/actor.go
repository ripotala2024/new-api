package audit

import "fmt"

// ActorKind 区分人工/自动/系统三类动作。
type ActorKind string

const (
	ActorKindUser   ActorKind = "user"
	ActorKindAuto   ActorKind = "auto"
	ActorKindSystem ActorKind = "system"
)

// Actor 是审计动作主体接口。
type Actor interface {
	String() string
	Kind() ActorKind
}

type userActor struct{ id int }

func (a userActor) String() string  { return fmt.Sprintf("ops-site:user:%d", a.id) }
func (a userActor) Kind() ActorKind { return ActorKindUser }

// UserActor 从主站用户 ID 创建 Actor（从 ginCtx c.GetInt("id") 取）。
func UserActor(mainstationUserID int) Actor { return userActor{id: mainstationUserID} }

type autoActor struct{ ruleID string }

func (a autoActor) String() string {
	if a.ruleID == "" {
		return "ops-site:auto"
	}
	return "ops-site:auto:" + a.ruleID
}
func (a autoActor) Kind() ActorKind { return ActorKindAuto }

// AutoActor 从规则 ID 创建 Actor；ruleID 为空时降级为 "ops-site:auto"。
func AutoActor(ruleID string) Actor { return autoActor{ruleID: ruleID} }

type systemActor struct{}

func (systemActor) String() string  { return "ops-site:system" }
func (systemActor) Kind() ActorKind { return ActorKindSystem }

// SystemActor 返回系统级动作 Actor（启动期/迁移/reconcile）。
func SystemActor() Actor { return systemActor{} }
