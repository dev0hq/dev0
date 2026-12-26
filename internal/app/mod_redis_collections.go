package app

import (
	"fmt"

	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/redisx"
	"github.com/dev0hq/dev0/internal/store"
)

func checkRedisProdConfirm(c store.DBConnection, confirmProd bool, action string) error {
	if db.IsProdEnv(c.Env) && !confirmProd {
		return fmt.Errorf("production Redis %s requires explicit confirmation", action)
	}
	return nil
}

// RedisHashScan returns one paginated HSCAN batch plus HLEN for a Redis hash key.
func (api *RedisAPI) RedisHashScan(connID, key string, cursor uint64, match string, count int64) (redisx.HashScanResult, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return redisx.HashScanResult{}, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return redisx.HashScanResult{}, err
	}
	return client.HashScan(c, pw, key, cursor, match, count)
}

// RedisHashSet sets or updates a field in a Redis hash (honoring ReadOnly and production confirmation).
func (api *RedisAPI) RedisHashSet(connID, key, field, value string, confirmProd bool) (int64, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return 0, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return 0, err
	}
	if err := checkRedisProdConfirm(c, confirmProd, "HSET"); err != nil {
		return 0, err
	}
	return client.HashSet(c, pw, key, field, value, deps.Config().SafeModeDefault)
}

// RedisHashDel removes one or more fields from a Redis hash (honoring ReadOnly and production confirmation).
func (api *RedisAPI) RedisHashDel(connID, key string, fields []string, confirmProd bool) (int64, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return 0, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return 0, err
	}
	if err := checkRedisProdConfirm(c, confirmProd, "HDEL"); err != nil {
		return 0, err
	}
	return client.HashDel(c, pw, key, fields, deps.Config().SafeModeDefault)
}

// RedisListRange returns one paginated LRANGE slice plus LLEN for a Redis list key.
func (api *RedisAPI) RedisListRange(connID, key string, start, stop int64) (redisx.ListRangeResult, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return redisx.ListRangeResult{}, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return redisx.ListRangeResult{}, err
	}
	return client.ListRange(c, pw, key, start, stop)
}

// RedisListPush prepends (LPUSH) or appends (RPUSH) values to a Redis list.
func (api *RedisAPI) RedisListPush(connID, key string, values []string, left, confirmProd bool) (int64, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return 0, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return 0, err
	}
	action := "RPUSH"
	if left {
		action = "LPUSH"
	}
	if err := checkRedisProdConfirm(c, confirmProd, action); err != nil {
		return 0, err
	}
	return client.ListPush(c, pw, key, values, left, deps.Config().SafeModeDefault)
}

// RedisListSet updates the list element at index via LSET.
func (api *RedisAPI) RedisListSet(connID, key string, index int64, value string, confirmProd bool) error {
	client, deps, err := api.m.state()
	if err != nil {
		return err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return err
	}
	if err := checkRedisProdConfirm(c, confirmProd, "LSET"); err != nil {
		return err
	}
	return client.ListSet(c, pw, key, index, value, deps.Config().SafeModeDefault)
}

// RedisListRem removes matching elements from a Redis list via LREM.
func (api *RedisAPI) RedisListRem(connID, key string, count int64, value string, confirmProd bool) (int64, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return 0, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return 0, err
	}
	if err := checkRedisProdConfirm(c, confirmProd, "LREM"); err != nil {
		return 0, err
	}
	return client.ListRem(c, pw, key, count, value, deps.Config().SafeModeDefault)
}

// RedisSetScan returns one paginated SSCAN batch plus SCARD for a Redis set key.
func (api *RedisAPI) RedisSetScan(connID, key string, cursor uint64, match string, count int64) (redisx.SetScanResult, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return redisx.SetScanResult{}, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return redisx.SetScanResult{}, err
	}
	return client.SetScan(c, pw, key, cursor, match, count)
}

// RedisSetAdd adds one or more members to a Redis set via SADD.
func (api *RedisAPI) RedisSetAdd(connID, key string, members []string, confirmProd bool) (int64, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return 0, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return 0, err
	}
	if err := checkRedisProdConfirm(c, confirmProd, "SADD"); err != nil {
		return 0, err
	}
	return client.SetAdd(c, pw, key, members, deps.Config().SafeModeDefault)
}

// RedisSetRem removes one or more members from a Redis set via SREM.
func (api *RedisAPI) RedisSetRem(connID, key string, members []string, confirmProd bool) (int64, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return 0, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return 0, err
	}
	if err := checkRedisProdConfirm(c, confirmProd, "SREM"); err != nil {
		return 0, err
	}
	return client.SetRem(c, pw, key, members, deps.Config().SafeModeDefault)
}

// RedisZSetRange returns one paginated ZRANGE WITHSCORES slice plus ZCARD for a Redis sorted set key.
func (api *RedisAPI) RedisZSetRange(connID, key string, start, stop int64) (redisx.ZSetRangeResult, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return redisx.ZSetRangeResult{}, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return redisx.ZSetRangeResult{}, err
	}
	return client.ZSetRange(c, pw, key, start, stop)
}

// RedisZSetAdd adds or updates one member's score in a Redis sorted set via ZADD.
func (api *RedisAPI) RedisZSetAdd(connID, key string, score float64, member string, confirmProd bool) (int64, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return 0, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return 0, err
	}
	if err := checkRedisProdConfirm(c, confirmProd, "ZADD"); err != nil {
		return 0, err
	}
	return client.ZSetAdd(c, pw, key, score, member, deps.Config().SafeModeDefault)
}

// RedisZSetRem removes one or more members from a Redis sorted set via ZREM.
func (api *RedisAPI) RedisZSetRem(connID, key string, members []string, confirmProd bool) (int64, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return 0, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return 0, err
	}
	if err := checkRedisProdConfirm(c, confirmProd, "ZREM"); err != nil {
		return 0, err
	}
	return client.ZSetRem(c, pw, key, members, deps.Config().SafeModeDefault)
}
