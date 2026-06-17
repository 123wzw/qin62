#!/bin/bash

set -e

COLOR_GREEN='\033[0;32m'
COLOR_YELLOW='\033[1;33m'
COLOR_BLUE='\033[0;34m'
COLOR_CYAN='\033[0;36m'
COLOR_RED='\033[0;31m'
COLOR_RESET='\033[0m'

MESH_API="${MESH_API:-http://localhost:8080}"
SERVICE_NAME="${SERVICE_NAME:-user-service}"
DURATION="${DURATION:-300}"

print_header() {
    echo -e "${COLOR_BLUE}===============================================${COLOR_RESET}"
    echo -e "${COLOR_CYAN}  Service Mesh Traffic Shift Demo${COLOR_RESET}"
    echo -e "${COLOR_BLUE}===============================================${COLOR_RESET}"
    echo ""
}

print_step() {
    echo -e "\n${COLOR_YELLOW}▶ $1${COLOR_RESET}"
}

print_success() {
    echo -e "${COLOR_GREEN}✓ $1${COLOR_RESET}"
}

print_error() {
    echo -e "${COLOR_RED}✗ $1${COLOR_RESET}"
}

check_mesh_health() {
    print_step "Checking Mesh API health..."
    if curl -s -f "${MESH_API}/health" > /dev/null 2>&1; then
        print_success "Mesh API is healthy"
    else
        print_error "Mesh API is not healthy at ${MESH_API}"
        exit 1
    fi
}

get_current_traffic() {
    echo "Current traffic distribution:"
    curl -s "${MESH_API}/api/v1/traffic/${SERVICE_NAME}" | python3 -m json.tool 2>/dev/null || curl -s "${MESH_API}/api/v1/traffic/${SERVICE_NAME}"
    echo ""
}

shift_traffic() {
    local v1_weight=$1
    local v2_weight=$2
    
    print_step "Shifting traffic: v1=${v1_weight}%, v2=${v2_weight}%"
    
    response=$(curl -s -X POST "${MESH_API}/api/v1/traffic/${SERVICE_NAME}" \
        -H "Content-Type: application/json" \
        -d "{\"v1_weight\": ${v1_weight}, \"v2_weight\": ${v2_weight}}")
    
    if echo "$response" | grep -q "ok"; then
        print_success "Traffic shifted successfully"
        echo "$response" | python3 -m json.tool 2>/dev/null || echo "$response"
    else
        print_error "Failed to shift traffic"
        echo "$response"
        exit 1
    fi
}

send_test_traffic() {
    local duration=$1
    local interval=0.1
    local total_requests=0
    local v1_count=0
    local v2_count=0
    
    print_step "Sending test traffic for ${duration} seconds..."
    
    end_time=$((SECONDS + duration))
    
    while [ $SECONDS -lt $end_time ]; do
        response=$(curl -s -o /dev/null -w "%{http_code}:%{header_X-Backend}" \
            -H "X-Request-ID: req-${RANDOM}" \
            "${MESH_API}/api/v1/users" 2>/dev/null || echo "000:unknown")
        
        status_code=$(echo "$response" | cut -d: -f1)
        backend=$(echo "$response" | cut -d: -f2)
        
        total_requests=$((total_requests + 1))
        
        if echo "$backend" | grep -q "v1"; then
            v1_count=$((v1_count + 1))
        elif echo "$backend" | grep -q "v2"; then
            v2_count=$((v2_count + 1))
        fi
        
        sleep $interval
    done
    
    echo ""
    echo "Results:"
    echo "  Total requests: ${total_requests}"
    echo "  v1: ${v1_count} ($(echo "scale=2; ${v1_count}*100/${total_requests}" | bc)%)"
    echo "  v2: ${v2_count} ($(echo "scale=2; ${v2_count}*100/${total_requests}" | bc)%)"
}

verify_metrics() {
    print_step "Verifying Prometheus metrics..."
    
    if curl -s -f "${MESH_API}/metrics" | grep -q "request_total"; then
        print_success "Metrics endpoint is available"
        echo "Request metrics:"
        curl -s "${MESH_API}/metrics" | grep "^request_total" | head -5
    else
        echo "Note: Metrics endpoint not available or no metrics yet"
    fi
}

rollback_traffic() {
    print_step "Rolling back to 100% v1..."
    shift_traffic 100 0
}

print_usage() {
    echo "Usage: $0 [OPTIONS]"
    echo ""
    echo "Options:"
    echo "  --api URL         Mesh API URL (default: http://localhost:8080)"
    echo "  --service NAME    Service name (default: user-service)"
    echo "  --duration SEC    Test traffic duration in seconds (default: 300)"
    echo "  --no-rollback     Don't rollback traffic after demo"
    echo "  -h, --help        Show this help message"
    echo ""
    echo "Example:"
    echo "  MESH_API=http://mesh.example.com $0"
    echo "  $0 --service order-service --duration 60"
}

NO_ROLLBACK=false

while [[ $# -gt 0 ]]; do
    case $1 in
        --api)
            MESH_API="$2"
            shift 2
            ;;
        --service)
            SERVICE_NAME="$2"
            shift 2
            ;;
        --duration)
            DURATION="$2"
            shift 2
            ;;
        --no-rollback)
            NO_ROLLBACK=true
            shift
            ;;
        -h|--help)
            print_usage
            exit 0
            ;;
        *)
            echo "Unknown option: $1"
            print_usage
            exit 1
            ;;
    esac
done

trap 'echo -e "\n${COLOR_YELLOW}Interrupted!${COLOR_RESET}"; if [ "$NO_ROLLBACK" = false ]; then rollback_traffic; fi; exit 130' INT

print_header

echo "Configuration:"
echo "  Mesh API:    ${MESH_API}"
echo "  Service:     ${SERVICE_NAME}"
echo "  Duration:    ${DURATION}s"
echo "  Auto-rollback: $(if [ "$NO_ROLLBACK" = false ]; then echo "yes"; else echo "no"; fi)"
echo ""

check_mesh_health
get_current_traffic

echo ""
echo -e "${COLOR_BLUE}Traffic Shift Schedule:${COLOR_RESET}"
echo "  1. 100% v1  → 0% v2  (baseline)"
echo "  2. 90% v1   → 10% v2 (canary)"
echo "  3. 70% v1   → 30% v2"
echo "  4. 50% v1   → 50% v2 (split)"
echo "  5. 20% v1   → 80% v2"
echo "  6. 0% v1    → 100% v2 (full rollout)"
echo "  7. Rollback to 100% v1"
echo ""

STEPS=(
    "100:0:5"
    "90:10:10"
    "70:30:10"
    "50:50:10"
    "20:80:10"
    "0:100:5"
)

for step in "${STEPS[@]}"; do
    v1=$(echo "$step" | cut -d: -f1)
    v2=$(echo "$step" | cut -d: -f2)
    duration=$(echo "$step" | cut -d: -f3)
    
    shift_traffic "$v1" "$v2"
    sleep 2
    send_test_traffic "$duration"
    get_current_traffic
done

verify_metrics

if [ "$NO_ROLLBACK" = false ]; then
    rollback_traffic
else
    echo -e "\n${COLOR_YELLOW}Skipping rollback as requested${COLOR_RESET}"
fi

echo ""
echo -e "${COLOR_GREEN}===============================================${COLOR_RESET}"
echo -e "${COLOR_GREEN}  Traffic Shift Demo Complete!${COLOR_RESET}"
echo -e "${COLOR_GREEN}===============================================${COLOR_RESET}"
echo ""
echo "To see detailed metrics, visit: ${MESH_API}/metrics"
echo "To check service status, visit: ${MESH_API}/api/v1/config"
