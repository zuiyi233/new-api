package model

// 仅供测试的内存 RESP 服务器：支持 user/token cache 守卫、原子 reserve（WATCH/MULTI/EXEC）
// 与缓存同步测试所需的最小命令集
// （PING/SET/TTL/EXISTS/HSET/HGETALL/HINCRBY/EXPIRE/DEL/WATCH/UNWATCH/MULTI/EXEC/DISCARD）。
// 本机无真实 Redis 且无法新增 miniredis 依赖（离线），以该确定性实现完成行为回归。

import (
	"bufio"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type miniRedisCommand struct {
	name string
	args []string
}

// miniRedisConn 保存连接级状态（MULTI 队列、WATCH 集合），与真实 Redis 的连接语义一致：
// MULTI/EXEC/WATCH 只影响当前连接；EXEC/DISCARD/UNWATCH 清除连接状态。
type miniRedisConn struct {
	srv     *miniRedis
	queue   []miniRedisCommand
	inMulti bool
	watched map[string]int64
}

type miniRedis struct {
	mu          sync.Mutex
	ln          net.Listener
	data        map[string]map[string]string
	exp         map[string]time.Time
	keyVersions map[string]int64 // 每次键被写入时递增，用于 WATCH 冲突检测
	nextVersion int64
	failRules   []miniRedisFailRule // 可注入故障：命令名+key 命中即返回错误
}

// miniRedisFailRule 描述一条故障注入规则：cmd 为命令名（不区分大小写），key 为
// 受影响键（空表示匹配所有键），msg 为注入的错误消息。
type miniRedisFailRule struct {
	cmd string
	key string
	msg string
}

// setFailCommand 注入一条故障规则（幂等追加，供 fail-closed/fail-open 测试使用）。
func (s *miniRedis) setFailCommand(cmd string, key string, msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failRules = append(s.failRules, miniRedisFailRule{cmd: strings.ToUpper(cmd), key: key, msg: msg})
}

// clearFailCommands 清空全部故障注入规则。
func (s *miniRedis) clearFailCommands() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failRules = nil
}

// failCommand 命中故障规则时返回注入的错误消息；调用方需持有 mu。
func (s *miniRedis) failCommand(cmd *miniRedisCommand) (string, bool) {
	for _, rule := range s.failRules {
		if rule.cmd == cmd.name && (rule.key == "" || (len(cmd.args) > 0 && rule.key == cmd.args[0])) {
			return rule.msg, true
		}
	}
	return "", false
}

// newMiniRedis 启动一个监听随机端口的测试用 Redis 服务器，随测试结束自动关闭。
func newMiniRedis(t *testing.T) *miniRedis {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	requireNoError(t, err)
	srv := &miniRedis{
		ln:          ln,
		data:        make(map[string]map[string]string),
		exp:         make(map[string]time.Time),
		keyVersions: make(map[string]int64),
	}
	go srv.serve()
	t.Cleanup(func() { _ = ln.Close() })
	return srv
}

func requireNoError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func (s *miniRedis) Addr() string {
	return s.ln.Addr().String()
}

// keyExists 供测试断言：key 是否存在于服务器（模拟 EXISTS 语义，含过期清理）。
func (s *miniRedis) keyExists(t *testing.T, key string) bool {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.purgeExpired(key) {
		return false
	}
	_, ok := s.data[key]
	return ok
}

// FastForward 把所有键的过期时间提前 d（模拟时间流逝，供 fence 过期等测试）。
func (s *miniRedis) FastForward(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, exp := range s.exp {
		s.exp[key] = exp.Add(-d)
	}
}

// purgeExpired 若键已过期则删除并返回 true（调用方需持有 mu）。
func (s *miniRedis) purgeExpired(key string) bool {
	expires, ok := s.exp[key]
	if !ok {
		return false
	}
	if time.Until(expires) <= 0 {
		delete(s.data, key)
		delete(s.exp, key)
		return true
	}
	return false
}

// bumpVersion 在键被写入时推进版本号（供 WATCH 冲突检测）。
func (s *miniRedis) bumpVersion(key string) {
	s.nextVersion++
	s.keyVersions[key] = s.nextVersion
}

func (s *miniRedis) serve() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handleConn(conn)
	}
}

func (s *miniRedis) handleConn(conn net.Conn) {
	defer conn.Close()
	connState := &miniRedisConn{srv: s, watched: make(map[string]int64)}
	reader := bufio.NewReader(conn)
	for {
		cmd, err := readCommand(reader)
		if err != nil {
			return
		}
		replies := connState.execute(cmd)
		for _, reply := range replies {
			if _, err := conn.Write([]byte(reply)); err != nil {
				return
			}
		}
	}
}

func readCommand(reader *bufio.Reader) (*miniRedisCommand, error) {
	line, err := reader.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimRight(line, "\r\n")
	if !strings.HasPrefix(line, "*") {
		return nil, fmt.Errorf("unsupported inline command: %q", line)
	}
	count, err := strconv.Atoi(strings.TrimPrefix(line, "*"))
	if err != nil {
		return nil, err
	}
	args := make([]string, 0, count)
	for i := 0; i < count; i++ {
		lenLine, err := reader.ReadString('\n')
		if err != nil {
			return nil, err
		}
		lenLine = strings.TrimRight(lenLine, "\r\n")
		if !strings.HasPrefix(lenLine, "$") {
			return nil, fmt.Errorf("expected bulk string header, got %q", lenLine)
		}
		strLen, err := strconv.Atoi(strings.TrimPrefix(lenLine, "$"))
		if err != nil {
			return nil, err
		}
		buf := make([]byte, strLen+2)
		if _, err := readFull(reader, buf); err != nil {
			return nil, err
		}
		args = append(args, string(buf[:strLen]))
	}
	if len(args) == 0 {
		return nil, fmt.Errorf("empty command array")
	}
	return &miniRedisCommand{name: strings.ToUpper(args[0]), args: args[1:]}, nil
}

func readFull(reader *bufio.Reader, buf []byte) (int, error) {
	total := 0
	for total < len(buf) {
		n, err := reader.Read(buf[total:])
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

// execute 执行一条命令并返回 0..N 个 RESP 回复（MULTI 队列期间返回空）。
// 连接级状态（MULTI 队列、WATCH 集合）保存在 conn 上；数据操作走 srv.execSingle（全局锁）。
func (c *miniRedisConn) execute(cmd *miniRedisCommand) []string {
	s := c.srv
	if cmd.name == "MULTI" {
		c.queue = nil
		c.inMulti = true
		return []string{simpleReply("OK")}
	}
	if c.inMulti {
		if cmd.name == "EXEC" {
			c.inMulti = false
			queued := c.queue
			c.queue = nil
			s.mu.Lock()
			defer s.mu.Unlock()
			aborted := s.watchedDirty(c.watched)
			if aborted {
				// WATCH 冲突：EXEC 返回 null array，go-redis 映射为 TxFailedErr。
				c.watched = make(map[string]int64)
				return []string{nullArrayReply()}
			}
			replies := make([]string, 0, len(queued)+1)
			replies = append(replies, arrayHeader(len(queued)))
			for _, queuedCmd := range queued {
				replies = append(replies, s.execSingleLocked(&queuedCmd))
			}
			c.watched = make(map[string]int64)
			return replies
		}
		if cmd.name == "DISCARD" {
			c.inMulti = false
			c.queue = nil
			c.watched = make(map[string]int64)
			return []string{simpleReply("OK")}
		}
		c.queue = append(c.queue, *cmd)
		return []string{simpleReply("QUEUED")}
	}
	switch cmd.name {
	case "WATCH":
		s.mu.Lock()
		for _, key := range cmd.args {
			c.watched[key] = s.keyVersions[key]
		}
		s.mu.Unlock()
		return []string{simpleReply("OK")}
	case "UNWATCH":
		c.watched = make(map[string]int64)
		return []string{simpleReply("OK")}
	}
	return []string{s.execSingle(cmd)}
}

// watchedDirty 判断任一被 WATCH 的键在其后是否被写入（版本号推进）。
func (s *miniRedis) watchedDirty(watched map[string]int64) bool {
	for key, version := range watched {
		if s.keyVersions[key] != version {
			return true
		}
	}
	return false
}

// execSingle 执行单个命令；连接 goroutine 并发访问，全部 map 操作须持服务器级互斥锁。
func (s *miniRedis) execSingle(cmd *miniRedisCommand) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.execSingleLocked(cmd)
}

// execSingleLocked 执行命令时要求调用方已持有 s.mu；EXEC 用它保证整批命令
// 在服务级锁内完成，避免测试服务器把一个 Redis 事务拆成可插入的单命令。
func (s *miniRedis) execSingleLocked(cmd *miniRedisCommand) string {
	if msg, hit := s.failCommand(cmd); hit {
		return errorReply(msg)
	}
	switch cmd.name {
	case "PING":
		return simpleReply("PONG")
	case "GET":
		// GET key —— 供 auth-version fence Lua 的 redis.call('GET') 使用。
		if len(cmd.args) != 1 {
			return errorReply("wrong number of arguments for 'get' command")
		}
		s.purgeExpired(cmd.args[0])
		hash, ok := s.data[cmd.args[0]]
		if !ok {
			return nullBulkReply()
		}
		if value, ok := hash["__value__"]; ok {
			return bulkReply(value)
		}
		return nullBulkReply()
	case "MGET":
		// MGET key [key ...] —— 供 getUserAuthVersionFloor 读取 fence+committed。
		if len(cmd.args) == 0 {
			return errorReply("wrong number of arguments for 'mget' command")
		}
		replies := make([]string, 0, len(cmd.args))
		for _, key := range cmd.args {
			s.purgeExpired(key)
			hash, ok := s.data[key]
			if !ok {
				replies = append(replies, nullBulkReply())
				continue
			}
			if value, ok := hash["__value__"]; ok {
				replies = append(replies, bulkReply(value))
			} else {
				replies = append(replies, nullBulkReply())
			}
		}
		return multiBulkReply(replies)
	case "EVAL":
		// 仅支持 merged user.go 认证版本链路用到的两个 Lua 脚本（与
		// model/user_auth_cache.go 的脚本文本一致）；其余脚本显式报错（fail explicit）。
		return s.evalLocked(cmd.args)
	case "SET":
		// SET key value [EX seconds | PX milliseconds] [NX|XX] —— 仅支持测试用到的 EX/PX。
		if len(cmd.args) < 2 {
			return errorReply("wrong number of arguments for 'set' command")
		}
		key, value := cmd.args[0], cmd.args[1]
		ttl := time.Duration(0)
		for i := 2; i < len(cmd.args); {
			switch strings.ToUpper(cmd.args[i]) {
			case "EX":
				if i+1 >= len(cmd.args) {
					return errorReply("syntax error")
				}
				seconds, err := strconv.ParseInt(cmd.args[i+1], 10, 64)
				if err != nil {
					return errorReply("value is not an integer or out of range")
				}
				ttl = time.Duration(seconds) * time.Second
				i += 2
			case "PX":
				if i+1 >= len(cmd.args) {
					return errorReply("syntax error")
				}
				millis, err := strconv.ParseInt(cmd.args[i+1], 10, 64)
				if err != nil {
					return errorReply("value is not an integer or out of range")
				}
				ttl = time.Duration(millis) * time.Millisecond
				i += 2
			case "NX", "XX":
				// The mini server does not model conditional set semantics, but it
				// must still consume the option without looping.
				i++
			default:
				return errorReply("syntax error")
			}
		}
		hash := make(map[string]string)
		s.data[key] = hash
		hash["__value__"] = value
		if ttl > 0 {
			s.exp[key] = time.Now().Add(ttl)
		} else {
			delete(s.exp, key)
		}
		s.bumpVersion(key)
		return simpleReply("OK")
	case "TTL":
		if len(cmd.args) != 1 {
			return errorReply("wrong number of arguments for 'ttl' command")
		}
		return integerReply(s.ttlSeconds(cmd.args[0]))
	case "EXISTS":
		count := 0
		for _, key := range cmd.args {
			if s.purgeExpired(key) {
				continue
			}
			if _, ok := s.data[key]; ok {
				count++
			}
		}
		return integerReply(count)
	case "DEL":
		count := 0
		for _, key := range cmd.args {
			s.purgeExpired(key)
			if _, ok := s.data[key]; ok {
				delete(s.data, key)
				delete(s.exp, key)
				s.bumpVersion(key)
				count++
			}
		}
		return integerReply(count)
	case "EXPIRE":
		if len(cmd.args) != 2 {
			return errorReply("wrong number of arguments for 'expire' command")
		}
		s.purgeExpired(cmd.args[0])
		if _, ok := s.data[cmd.args[0]]; !ok {
			return integerReply(0)
		}
		seconds, err := strconv.Atoi(cmd.args[1])
		if err != nil {
			return errorReply("value is not an integer or out of range")
		}
		if seconds <= 0 {
			delete(s.data, cmd.args[0])
			delete(s.exp, cmd.args[0])
			s.bumpVersion(cmd.args[0])
			return integerReply(0)
		}
		s.exp[cmd.args[0]] = time.Now().Add(time.Duration(seconds) * time.Second)
		s.bumpVersion(cmd.args[0])
		return integerReply(1)
	case "HSET":
		if len(cmd.args) < 3 || (len(cmd.args)-1)%2 != 0 {
			return errorReply("wrong number of arguments for 'hset' command")
		}
		key := cmd.args[0]
		s.purgeExpired(key)
		hash, ok := s.data[key]
		if !ok {
			hash = make(map[string]string)
			s.data[key] = hash
		}
		added := 0
		for i := 1; i < len(cmd.args); i += 2 {
			if _, exists := hash[cmd.args[i]]; !exists {
				added++
			}
			hash[cmd.args[i]] = cmd.args[i+1]
		}
		s.bumpVersion(key)
		return integerReply(added)
	case "HGETALL":
		if len(cmd.args) != 1 {
			return errorReply("wrong number of arguments for 'hgetall' command")
		}
		s.purgeExpired(cmd.args[0])
		hash, ok := s.data[cmd.args[0]]
		if !ok {
			return arrayHeader(0)
		}
		flat := make([]string, 0, len(hash)*2)
		for field, value := range hash {
			flat = append(flat, field, value)
		}
		return stringArrayReply(flat)
	case "HINCRBY":
		if len(cmd.args) != 3 {
			return errorReply("wrong number of arguments for 'hincrby' command")
		}
		delta, err := strconv.ParseInt(cmd.args[2], 10, 64)
		if err != nil {
			return errorReply("value is not an integer or out of range")
		}
		s.purgeExpired(cmd.args[0])
		hash, ok := s.data[cmd.args[0]]
		if !ok {
			hash = make(map[string]string)
			s.data[cmd.args[0]] = hash
		}
		current, err := strconv.ParseInt(hash[cmd.args[1]], 10, 64)
		if err != nil {
			return errorReply("hash value is not an integer")
		}
		current += delta
		hash[cmd.args[1]] = strconv.FormatInt(current, 10)
		s.bumpVersion(cmd.args[0])
		return integerReply(int(current))
	default:
		return errorReply(fmt.Sprintf("unknown command '%s'", strings.ToLower(cmd.name)))
	}
}

func (s *miniRedis) ttlSeconds(key string) int {
	if _, ok := s.data[key]; !ok {
		return -2
	}
	expires, ok := s.exp[key]
	if !ok {
		return -1
	}
	remaining := time.Until(expires)
	if remaining <= 0 {
		delete(s.data, key)
		delete(s.exp, key)
		s.bumpVersion(key)
		return -2
	}
	seconds := int(remaining.Seconds())
	if seconds < 1 {
		seconds = 1
	}
	return seconds
}

func simpleReply(value string) string {
	return "+" + value + "\r\n"
}

func errorReply(message string) string {
	return "-ERR " + message + "\r\n"
}

func integerReply(value int) string {
	return ":" + strconv.Itoa(value) + "\r\n"
}

func nullArrayReply() string {
	return "*-1\r\n"
}

func arrayHeader(count int) string {
	return "*" + strconv.Itoa(count) + "\r\n"
}

func stringArrayReply(values []string) string {
	var sb strings.Builder
	sb.WriteString(arrayHeader(len(values)))
	for _, value := range values {
		sb.WriteString("$" + strconv.Itoa(len(value)) + "\r\n" + value + "\r\n")
	}
	return sb.String()
}

// bulkReply 返回一个 RESP bulk string（go-redis GET/MGET 的 String/Result 读取）。
func bulkReply(value string) string {
	return "$" + strconv.Itoa(len(value)) + "\r\n" + value + "\r\n"
}

// nullBulkReply 返回 RESP null bulk（go-redis 映射为 redis.Nil / MGet 的 nil 元素）。
func nullBulkReply() string {
	return "$-1\r\n"
}

// multiBulkReply 返回一个 RESP 数组，元素已由调用方构造好（含 null bulk）。
func multiBulkReply(elements []string) string {
	var sb strings.Builder
	sb.WriteString(arrayHeader(len(elements)))
	for _, element := range elements {
		sb.WriteString(element)
	}
	return sb.String()
}

// evalLocked 实现合并后认证版本链路用到的两个 Lua 脚本（与
// model/user_auth_cache.go 的脚本文本逐字符一致）。参数为 EVAL <script>
// <numkeys> <key...> <arg...>。其余脚本显式报错，避免测试里静默产生错误语义。
func (s *miniRedis) evalLocked(args []string) string {
	if len(args) < 2 {
		return errorReply("wrong number of arguments for 'eval' command")
	}
	script := strings.TrimSpace(args[0])
	numKeys, err := strconv.Atoi(args[1])
	if err != nil || numKeys < 0 || 2+numKeys > len(args) {
		return errorReply("invalid number of keys")
	}
	keys := args[2 : 2+numKeys]
	argv := args[2+numKeys:]

	switch script {
	case setUserAuthVersionFenceScript:
		// local current = tonumber(redis.call('GET', KEYS[1]) or '0')
		// local incoming = tonumber(ARGV[1])
		// if current < incoming then SET KEYS[1] ARGV[1] EX ARGV[2]
		// elseif current == incoming then EXPIRE KEYS[1] ARGV[2]
		// elseif TTL KEYS[1] < 0 then EXPIRE KEYS[1] ARGV[2]
		// end; return 1
		if len(keys) != 1 || len(argv) != 2 {
			return errorReply("wrong number of arguments for auth fence script")
		}
		incoming, parseErr := strconv.ParseInt(argv[0], 10, 64)
		if parseErr != nil || incoming <= 0 {
			return errorReply("value is not an integer or out of range")
		}
		current := s.getIntValueLocked(keys[0])
		ttl := time.Duration(0)
		if ttlInt, ttlErr := strconv.ParseInt(argv[1], 10, 64); ttlErr == nil {
			ttl = time.Duration(ttlInt) * time.Second
		}
		switch {
		case current < incoming:
			s.setStringValueLocked(keys[0], argv[0], ttl)
		case current == incoming:
			s.exp[keys[0]] = time.Now().Add(ttl)
			s.bumpVersion(keys[0])
		case s.ttlSeconds(keys[0]) < 0:
			s.exp[keys[0]] = time.Now().Add(ttl)
			s.bumpVersion(keys[0])
		}
		return integerReply(1)
	case publishCommittedUserAuthVersionScript:
		// local incoming = tonumber(ARGV[1])
		// local committed = tonumber(GET KEYS[1] or '0')
		// local pending = tonumber(GET KEYS[2] or '0')
		// if committed < incoming then SET KEYS[1] ARGV[1] end
		// if pending > 0 and pending <= incoming then DEL KEYS[2] end
		// return 1
		if len(keys) != 2 || len(argv) != 1 {
			return errorReply("wrong number of arguments for committed version script")
		}
		incoming, parseErr := strconv.ParseInt(argv[0], 10, 64)
		if parseErr != nil || incoming <= 0 {
			return errorReply("value is not an integer or out of range")
		}
		committed := s.getIntValueLocked(keys[0])
		pending := s.getIntValueLocked(keys[1])
		if committed < incoming {
			s.setStringValueLocked(keys[0], argv[0], 0)
		}
		if pending > 0 && pending <= incoming {
			if _, ok := s.data[keys[1]]; ok {
				delete(s.data, keys[1])
				delete(s.exp, keys[1])
				s.bumpVersion(keys[1])
			}
		}
		return integerReply(1)
	default:
		return errorReply("unsupported lua script for mini redis")
	}
}

// getIntValueLocked 读取 SET 型字符串值（内部以 hash["__value__"] 存储）；键缺失返回 0。
func (s *miniRedis) getIntValueLocked(key string) int64 {
	s.purgeExpired(key)
	hash, ok := s.data[key]
	if !ok {
		return 0
	}
	value, ok := hash["__value__"]
	if !ok {
		return 0
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0
	}
	return parsed
}

// setStringValueLocked 写入一个 SET 型字符串值；ttl<=0 表示永不过期。
func (s *miniRedis) setStringValueLocked(key, value string, ttl time.Duration) {
	hash := make(map[string]string)
	s.data[key] = hash
	hash["__value__"] = value
	if ttl > 0 {
		s.exp[key] = time.Now().Add(ttl)
	} else {
		delete(s.exp, key)
	}
	s.bumpVersion(key)
}

// setUserAuthVersionFenceScript / publishCommittedUserAuthVersionScript 与
// model/user_auth_cache.go 中对应 Lua 脚本逐字符一致（mini EVAL 按文本识别）。
const setUserAuthVersionFenceScript = `local current = tonumber(redis.call('GET', KEYS[1]) or '0')
local incoming = tonumber(ARGV[1])
if current < incoming then
  redis.call('SET', KEYS[1], ARGV[1], 'EX', ARGV[2])
elseif current == incoming then
  redis.call('EXPIRE', KEYS[1], ARGV[2])
elseif redis.call('TTL', KEYS[1]) < 0 then
  redis.call('EXPIRE', KEYS[1], ARGV[2])
end
return 1`

const publishCommittedUserAuthVersionScript = `local incoming = tonumber(ARGV[1])
local committed = tonumber(redis.call('GET', KEYS[1]) or '0')
local pending = tonumber(redis.call('GET', KEYS[2]) or '0')
if committed < incoming then
  redis.call('SET', KEYS[1], ARGV[1])
end
if pending > 0 and pending <= incoming then
  redis.call('DEL', KEYS[2])
end
return 1`
