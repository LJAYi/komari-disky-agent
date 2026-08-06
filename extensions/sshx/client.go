// Package sshx provides the narrow SSH transport used by remote extension
// providers. Providers still own and constrain the commands they execute.
package sshx

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

type Config struct {
	Address               string
	User                  string
	PrivateKeyPath        string
	PrivateKey            string
	PrivateKeyPassphrase  string
	Password              string
	HostKeyFingerprint    string
	InsecureIgnoreHostKey bool
	Timeout               time.Duration
}

type Client struct {
	config    Config
	sshConfig *ssh.ClientConfig

	mu     sync.Mutex
	client *ssh.Client
	conn   net.Conn
}

func New(config Config) (*Client, error) {
	config.Address = strings.TrimSpace(config.Address)
	config.User = strings.TrimSpace(config.User)
	if config.Address == "" {
		return nil, errors.New("SSH address is required")
	}
	if config.User == "" {
		return nil, errors.New("SSH user is required")
	}
	if config.Timeout <= 0 {
		config.Timeout = 10 * time.Second
	}
	auth, err := authMethods(config)
	if err != nil {
		return nil, err
	}
	hostKeyCallback, err := hostKeyCallback(config)
	if err != nil {
		return nil, err
	}
	return &Client{config: config, sshConfig: &ssh.ClientConfig{
		User: config.User, Auth: auth, HostKeyCallback: hostKeyCallback, Timeout: config.Timeout,
	}}, nil
}

func (c *Client) Run(ctx context.Context, command string) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	output, err := c.runLocked(ctx, command)
	if err == nil || ctx.Err() != nil || isRemoteExit(err) {
		return output, err
	}
	c.closeLocked()
	return c.runLocked(ctx, command)
}

func isRemoteExit(err error) bool {
	var exitError *ssh.ExitError
	var missingError *ssh.ExitMissingError
	return errors.As(err, &exitError) || errors.As(err, &missingError)
}

func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closeLocked()
	return nil
}

func (c *Client) runLocked(ctx context.Context, command string) ([]byte, error) {
	client, err := c.clientLocked(ctx)
	if err != nil {
		return nil, err
	}
	if c.conn != nil {
		_ = c.conn.SetDeadline(time.Now().Add(c.config.Timeout))
		defer c.conn.SetDeadline(time.Time{})
	}
	session, err := client.NewSession()
	if err != nil {
		return nil, fmt.Errorf("create SSH session: %w", err)
	}
	defer session.Close()
	type result struct {
		output []byte
		err    error
	}
	done := make(chan result, 1)
	go func() {
		output, runErr := session.CombinedOutput(command)
		done <- result{output: output, err: runErr}
	}()
	select {
	case <-ctx.Done():
		_ = session.Close()
		return nil, ctx.Err()
	case result := <-done:
		if result.err != nil {
			return result.output, fmt.Errorf("run SSH command: %w", result.err)
		}
		return result.output, nil
	}
}

func (c *Client) clientLocked(ctx context.Context) (*ssh.Client, error) {
	if c.client != nil {
		if _, _, err := c.client.SendRequest("keepalive@openssh.com", true, nil); err == nil {
			return c.client, nil
		}
		c.closeLocked()
	}
	dialer := net.Dialer{Timeout: c.config.Timeout}
	conn, err := dialer.DialContext(ctx, "tcp", c.config.Address)
	if err != nil {
		return nil, fmt.Errorf("dial SSH: %w", err)
	}
	sshConn, channels, requests, err := ssh.NewClientConn(conn, c.config.Address, c.sshConfig)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("SSH handshake: %w", err)
	}
	c.conn = conn
	c.client = ssh.NewClient(sshConn, channels, requests)
	return c.client, nil
}

func (c *Client) closeLocked() {
	if c.client != nil {
		_ = c.client.Close()
	} else if c.conn != nil {
		_ = c.conn.Close()
	}
	c.client = nil
	c.conn = nil
}

func authMethods(config Config) ([]ssh.AuthMethod, error) {
	keyData := []byte(config.PrivateKey)
	if config.PrivateKeyPath != "" {
		var err error
		keyData, err = os.ReadFile(config.PrivateKeyPath)
		if err != nil {
			return nil, fmt.Errorf("read SSH private key: %w", err)
		}
	}
	methods := make([]ssh.AuthMethod, 0, 2)
	if len(keyData) > 0 {
		var signer ssh.Signer
		var err error
		if config.PrivateKeyPassphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(keyData, []byte(config.PrivateKeyPassphrase))
		} else {
			signer, err = ssh.ParsePrivateKey(keyData)
		}
		if err != nil {
			return nil, fmt.Errorf("parse SSH private key: %w", err)
		}
		methods = append(methods, ssh.PublicKeys(signer))
	}
	if config.Password != "" {
		methods = append(methods, ssh.Password(config.Password))
	}
	if len(methods) == 0 {
		return nil, errors.New("no SSH authentication method configured")
	}
	return methods, nil
}

func hostKeyCallback(config Config) (ssh.HostKeyCallback, error) {
	if config.InsecureIgnoreHostKey {
		return ssh.InsecureIgnoreHostKey(), nil //nolint:gosec // explicit opt-in
	}
	want := strings.TrimSpace(config.HostKeyFingerprint)
	if want == "" {
		return nil, errors.New("SSH host key fingerprint is required unless insecure host key mode is enabled")
	}
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		if got := ssh.FingerprintSHA256(key); got != want {
			return fmt.Errorf("SSH host key mismatch: got %s", got)
		}
		return nil
	}, nil
}
