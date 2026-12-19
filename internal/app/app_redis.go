package app

import "github.com/dev0hq/dev0/internal/redisx"

func (a *App) RedisScan(connID, pattern string, cursor uint64, count int64) (redisx.ScanResult, error) {
	c, pw, err := a.resolveDBConn(connID)
	if err != nil {
		return redisx.ScanResult{}, err
	}
	return a.redisC.Scan(c, pw, pattern, cursor, count)
}

func (a *App) RedisGetKey(connID, key string) (redisx.KeyDetail, error) {
	c, pw, err := a.resolveDBConn(connID)
	if err != nil {
		return redisx.KeyDetail{}, err
	}
	return a.redisC.GetKey(c, pw, key)
}

func (a *App) RedisExec(connID, commandLine string) (string, error) {
	c, pw, err := a.resolveDBConn(connID)
	if err != nil {
		return "", err
	}
	return a.redisC.Exec(c, pw, commandLine, a.getConfig().SafeModeDefault)
}
