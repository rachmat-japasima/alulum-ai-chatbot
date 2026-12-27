package config

import (
	"errors"
	"net"
	"net/url"
	"regexp"
	"strings"
)

var (
	r2BucketPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	r2PrefixPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+(?:/[A-Za-z0-9._-]+)*$`)
	r2RegionPattern = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
)

func validateR2StorageConfig(endpoint, bucket, prefix, region, accessKeyID, secretAccessKey string) error {
	if endpoint == "" {
		return errors.New("KNOWLEDGE_R2_ENDPOINT is required when KNOWLEDGE_STORAGE_DRIVER=r2")
	}
	parsed, err := url.ParseRequestURI(endpoint)
	if err != nil || parsed.Host == "" || parsed.User != nil ||
		(parsed.Scheme != "https" && parsed.Scheme != "http") ||
		(parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("KNOWLEDGE_R2_ENDPOINT must be an absolute http or https URL without path, query, or fragment")
	}
	if parsed.Scheme == "http" && !isLoopbackHost(parsed.Hostname()) {
		return errors.New("KNOWLEDGE_R2_ENDPOINT must use https")
	}
	if !r2BucketPattern.MatchString(bucket) || strings.Contains(bucket, "..") || net.ParseIP(bucket) != nil {
		return errors.New("KNOWLEDGE_R2_BUCKET must be a valid S3 bucket name")
	}
	if prefix != "" && (len(prefix) > 512 || !r2PrefixPattern.MatchString(prefix) || hasDotPrefixSegment(prefix)) {
		return errors.New("KNOWLEDGE_R2_PREFIX must be relative path segments without traversal")
	}
	if !r2RegionPattern.MatchString(region) {
		return errors.New("KNOWLEDGE_R2_REGION must be a valid region name")
	}
	if accessKeyID == "" {
		return errors.New("KNOWLEDGE_R2_ACCESS_KEY_ID is required when KNOWLEDGE_STORAGE_DRIVER=r2")
	}
	if secretAccessKey == "" {
		return errors.New("KNOWLEDGE_R2_SECRET_ACCESS_KEY is required when KNOWLEDGE_STORAGE_DRIVER=r2")
	}
	if strings.ContainsAny(accessKeyID, "\r\n") || strings.ContainsAny(secretAccessKey, "\r\n") {
		return errors.New("KNOWLEDGE_R2 credentials are invalid")
	}
	return nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func hasDotPrefixSegment(prefix string) bool {
	for _, segment := range strings.Split(prefix, "/") {
		if segment == "." || segment == ".." {
			return true
		}
	}
	return false
}
