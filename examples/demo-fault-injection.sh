#!/bin/bash

set -e

COLOR_GREEN='\033[0;32m'
COLOR_YELLOW='\033[1;33m'
COLOR_BLUE='\033[0;34m'
COLOR_CYAN='\033[0;36m'
COLOR_RED='\033[0;31m'
COLOR_RESET='\033[0m'

MESH_API="${MESH_API:-http://localhost:8080}"
SERVICE_NAME="${SERVICE_NAME:-order-service}"

print_header() {
    echo -e "${COLOR_BLUE}===============================================${COLOR_RESET}"
    echo -e "${COLOR_CYAN}  Service Mesh Fault Injection Demo${COLOR_RESET}"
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

get_current_faults() {
    echo "Current fault injection rules:"
    curl -s "${MESH_API}/api/v1/faults/${SERVICE_NAME}" | python3 -m json.tool 2>/dev/null || curl -s "${MESH_API}/api/v1/faults/${SERVICE_NAME}"
    echo ""
}

inject_delay() {
    local percentage=$1
    local delay_ms=$2
    
    print_step "Injecting delay: ${percentage}% requests delayed by ${delay_ms}ms"
    
    response=$(curl -s -X POST "${MESH_API}/api/v1/faults/${SERVICE_NAME}/delay" \
        -H "Content-Type: application/json" \
        -d "{\"percentage\": ${percentage}, \"delay_ms\": ${delay_ms}}")
    
    if echo "$response" | grep -q "ok"; then
        print_success "Delay fault injected"
        echo "$response" | python3 -m json.tool 2>/dev/null || echo "$response"
    else
        print_error "Failed to inject delay fault"
        echo "$response"
        exit 1
    fi
}

inject_abort() {
    local percentage=$1
    local status_code=$2
    
    print_step "Injecting abort: ${percentage}% requests return ${status_code}"
    
    response=$(curl -s -X POST "${MESH_API}/api/v1/faults/${SERVICE_NAME}/abort" \
        -H "Content-Type: application/json" \
        -d "{\"percentage\": ${percentage}, \"status_code\": ${status_code}}")
    
    if echo "$response" | grep -q "ok"; then
        print_success "Abort fault injected"
        echo "$response" | python3 -m json.tool 2>/dev/null || echo "$response"
    else
        print_error "Failed to inject abort fault"
        echo "$response"
        exit 1
    fi
}

inject_combined() {
    local delay_pct=$1
    local delay_ms=$2
    local abort_pct=$3
    local status_code=$4
    
    print_step "Combined fault: ${delay_pct}% delay (${delay_ms}ms) + ${abort_pct}% abort (${status_code})"
    
    response=$(curl -s -X POST "${MESH_API}/api/v1/faults/${SERVICE_NAME}" \
        -H "Content-Type: application/json" \
        -d "{
            \"delay\": {\"percentage\": ${delay_pct}, \"delay_ms\": ${delay_ms}},
            \"abort\": {\"percentage\": ${abort_pct}, \"status_code\": ${status_code}}
        }")
    
    if echo "$response" | grep -q "ok"; then
        print_success "Combined fault injected"
        echo "$response" | python3 -m json.tool 2>/dev/null || echo "$response"
    else
        print_error "Failed to inject combined fault"
        echo "$response"
        exit 1
    fi
}

send_test_traffic() {
    local duration=${1:-10}
    local interval=${2:-0.2}
    local total_requests=0
    local success_count=0
    local error_count=0
    local total_latency=0
    local min_latency=999999
    local max_latency=0
    
    print_step "Sending test traffic for ${duration} seconds..."
    
    end_time=$((SECONDS + duration))
    
    while [ $SECONDS -lt $end_time ]; do
        start_time=$(date +%s%3N)
        
        response=$(curl -s -o /dev/null -w "%{http_code}:%{time_total}" \
            --max-time 5 \
            -H "X-Request-ID: req-${RANDOM}" \
            "${MESH_API}/api/v1/orders" 2>/dev/null || echo "000:5.0")
        
        status_code=$(echo "$response" | cut -d: -f1)
        latency=$(echo "$response" | cut -d: -f2)
        latency_ms=$(echo "scale=0; ${latency}*1000" | bc 2>/dev/null || echo "5000")
        
        total_requests=$((total_requests + 1))
        
        if [ "$status_code" = "200" ]; then
            success_count=$((success_count + 1))
        else
            error_count=$((error_count + 1))
        fi
        
        total_latency=$((total_latency + latency_ms))
        if [ "$latency_ms" -lt "$min_latency" ]; then
            min_latency=$latency_ms
        fi
        if [ "$latency_ms" -gt "$max_latency" ]; then
            max_latency=$latency_ms
        fi
        
        sleep $interval
    done
    
    avg_latency=$((total_latency / total_requests))
    success_rate=$(echo "scale=2; ${success_count}*100/${total_requests}" | bc)
    error_rate=$(echo "scale=2; ${error_count}*100/${total_requests}" | bc)
    
    echo ""
    echo "Results:"
    echo "  Total requests:    ${total_requests}"
    echo "  Successful:        ${success_count} (${success_rate}%)"
    echo "  Errors:            ${error_count} (${error_rate}%)"
    echo "  Avg latency:       ${avg_latency}ms"
    echo "  Min latency:       ${min_latency}ms"
    echo "  Max latency:       ${max_latency}ms"
    
    if [ "$avg_latency" -gt 500 ]; then
        echo -e "  ${COLOR_RED}High latency detected!${COLOR_RESET}"
    fi
    if [ "$error_count" -gt 0 ]; then
        echo -e "  ${COLOR_YELLOW}Errors detected${COLOR_RESET}"
    fi
}

clear_faults() {
    print_step "Clearing all fault injection rules..."
    
    response=$(curl -s -X DELETE "${MESH_API}/api/v1/faults/${SERVICE_NAME}")
    
    if echo "$response" | grep -q "ok"; then
        print_success "All faults cleared"
    else
        print_error "Failed to clear faults"
        echo "$response"
    fi
}

verify_circuit_breaker() {
    print_step "Verifying circuit breaker state..."
    
    cb_state=$(curl -s "${MESH_API}/api/v1/circuit-breaker/${SERVICE_NAME}" | python3 -c "import sys,json; d=json.load(sys.stdin); print(d.get('state','unknown'))" 2>/dev/null || echo "unknown")
    
    echo "  Circuit breaker state: ${cb_state}"
    
    if [ "$cb_state" = "OPEN" ]; then
        echo -e "  ${COLOR_YELLOW}Circuit breaker is OPEN - requests are being rejected${COLOR_RESET}"
    elif [ "$cb_state" = "HALF_OPEN" ]; then
        echo -e "  ${COLOR_YELLOW}Circuit breaker is HALF_OPEN - testing recovery${COLOR_RESET}"
    else
        print_success "Circuit breaker is CLOSED - operating normally"
    fi
}

run_chaos_scenario() {
    echo ""
    echo -e "${COLOR_RED}=== Chaos Scenario: Cascading Failure ===${COLOR_RESET}"
    echo ""
    
    inject_delay 50 2000
    send_test_traffic 15
    
    echo ""
    echo -e "${COLOR_RED}Increasing failure rate...${COLOR_RESET}"
    inject_abort 30 500
    send_test_traffic 15
    
    verify_circuit_breaker
    
    echo ""
    echo -e "${COLOR_RED}Worst case scenario...${COLOR_RESET}"
    inject_combined 40 3000 40 503
    send_test_traffic 20
    
    verify_circuit_breaker
}

print_usage() {
    echo "Usage: $0 [OPTIONS]"
    echo ""
    echo "Options:"
    echo "  --api URL         Mesh API URL (default: http://localhost:8080)"
    echo "  --service NAME    Service name (default: order-service)"
    echo "  --chaos           Run chaos engineering scenario"
    echo "  --no-clear        Don't clear faults after demo"
    echo "  -h, --help        Show this help message"
    echo ""
    echo "Example:"
    echo "  MESH_API=http://mesh.example.com $0"
    echo "  $0 --service payment-service --chaos"
}

CHAOS_MODE=false
NO_CLEAR=false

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
        --chaos)
            CHAOS_MODE=true
            shift
            ;;
        --no-clear)
            NO_CLEAR=true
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

trap 'echo -e "\n${COLOR_YELLOW}Interrupted!${COLOR_RESET}"; if [ "$NO_CLEAR" = false ]; then clear_faults; fi; exit 130' INT

print_header

echo "Configuration:"
echo "  Mesh API:    ${MESH_API}"
echo "  Service:     ${SERVICE_NAME}"
echo "  Chaos mode:  $(if [ "$CHAOS_MODE" = true ]; then echo "yes"; else echo "no"; fi)"
echo "  Auto-clear:  $(if [ "$NO_CLEAR" = false ]; then echo "yes"; else echo "no"; fi)"
echo ""

check_mesh_health
get_current_faults

echo ""
echo -e "${COLOR_BLUE}Fault Injection Demo Steps:${COLOR_RESET}"
echo "  1. Baseline (no faults)"
echo "  2. 20% requests delayed by 500ms"
echo "  3. 10% requests return 500 error"
echo "  4. Combined delay + abort"
echo "  5. $(if [ "$CHAOS_MODE" = true ]; then echo "Chaos scenario"; else echo "Clear all faults"; fi)"
echo ""

print_step "Baseline - no faults"
send_test_traffic 10
get_current_faults

echo ""
echo -e "${COLOR_BLUE}=== Step 1: Latency Injection ===${COLOR_RESET}"
inject_delay 20 500
send_test_traffic 15
get_current_faults

echo ""
echo -e "${COLOR_BLUE}=== Step 2: Error Injection ===${COLOR_RESET}"
clear_faults
sleep 2
inject_abort 10 500
send_test_traffic 15
get_current_faults

echo ""
echo -e "${COLOR_BLUE}=== Step 3: Combined Faults ===${COLOR_RESET}"
clear_faults
sleep 2
inject_combined 15 1000 5 503
send_test_traffic 20
get_current_faults
verify_circuit_breaker

if [ "$CHAOS_MODE" = true ]; then
    run_chaos_scenario
fi

if [ "$NO_CLEAR" = false ]; then
    clear_faults
    
    echo ""
    print_step "Final verification - all faults cleared"
    send_test_traffic 10
    verify_circuit_breaker
else
    echo -e "\n${COLOR_YELLOW}Skipping fault clearance as requested${COLOR_RESET}"
fi

echo ""
echo -e "${COLOR_GREEN}===============================================${COLOR_RESET}"
echo -e "${COLOR_GREEN}  Fault Injection Demo Complete!${COLOR_RESET}"
echo -e "${COLOR_GREEN}===============================================${COLOR_RESET}"
echo ""
echo "Key takeaways:"
echo "  ✓ Fault injection helps test system resilience"
echo "  ✓ Circuit breaker prevents cascading failures"
echo "  ✓ Monitor metrics at: ${MESH_API}/metrics"
echo "  ✓ Always clear faults after testing!"
