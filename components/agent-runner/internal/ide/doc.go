// Package ide 管理 Task Attempt 绑定的 code-server 宿主、扩展与进程回收。
// 它通过 Runner SessionBinding 校验归属，不承载已退役的 IDE RPC 协议，
// 也不替代个人项目 IDE 的 Owner、Conversation 与目录授权。
package ide
