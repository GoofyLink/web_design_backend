// Package platform 提供事务、业务错误、分页、审计和内容锁等共享能力。
// 内容锁使用数据库行锁协调多个 API/worker 进程，不能用单进程内存锁替换。
package platform
