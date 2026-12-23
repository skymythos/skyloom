package notification

import "testing"

// 环境真实表的心跳/CAS 写入不推进 UI 水位；后台观测状态及删除仍必须失效。
// provider.Ready/健康探测由集中 Observe 入口负责，本测试只证明持久生命周期部分。
func TestPostgresEnvironmentPersistentLifecycleIgnoresHeartbeat(t *testing.T) {
	pool := notificationPool(t)
	service := serviceFor(t, pool, Options{})
	execSQL(t, pool, `INSERT INTO user_personal_development_environments
	(id,user_id,handle,name,size,image,image_template_id,operating_system,cpu_millis,memory_mib,
	runtime_revision,template_ref,agent_cli_plan_json,agent_cli_statuses_json,pvc_name,pvc_uid,
	pvc_size_gib,storage_class_name,desired_state,observed_state,last_activity_at,revision,
	backup_status,legacy_migration_status,created_at,updated_at)
	VALUES('env1',$1,'handle1','Personal','standard','image','template','linux',2000,4096,
	'runtime1','template1','{}','[]','pvc1','pvc-uid1',10,'local-path','running','starting',now(),1,
	'pending','not_applicable',now(),now())`, userA)
	if got := readSnapshot(t, service, scopeA); got.Versions["environment.personal"] != "1" {
		t.Fatal(got)
	}
	execSQL(t, pool, `UPDATE user_personal_development_environments SET last_activity_at=now(),revision=revision+1,updated_at=now() WHERE id='env1'`)
	if got := readSnapshot(t, service, scopeA); got.Versions["environment.personal"] != "1" {
		t.Fatal(got)
	}
	execSQL(t, pool, `UPDATE user_personal_development_environments SET observed_state='running',revision=revision+1,updated_at=now() WHERE id='env1'`)
	if got := readSnapshot(t, service, scopeA); got.Versions["environment.personal"] != "2" {
		t.Fatal(got)
	}
	execSQL(t, pool, `DELETE FROM user_personal_development_environments WHERE id='env1'`)
	if got := readSnapshot(t, service, scopeA); got.Versions["environment.personal"] != "3" {
		t.Fatal(got)
	}
}
