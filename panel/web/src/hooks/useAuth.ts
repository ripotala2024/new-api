import { useState, useEffect } from 'react'
import axios from 'axios'

export function useAuth() {
  const [isLoggedIn, setIsLoggedIn] = useState(false)
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    const token = localStorage.getItem('token')
    if (token) {
      axios.defaults.headers.common['Authorization'] = `Bearer ${token}`
    }
    axios.get('/api/health')
      .then(() => setIsLoggedIn(!!token))
      .catch(() => setIsLoggedIn(false))
      .finally(() => setLoading(false))
  }, [])

  const login = async (password: string) => {
    const res = await axios.post('/api/login', { password })
    localStorage.setItem('token', res.data.token)
    axios.defaults.headers.common['Authorization'] = `Bearer ${res.data.token}`
    setIsLoggedIn(true)
  }

  const logout = () => {
    localStorage.removeItem('token')
    delete axios.defaults.headers.common['Authorization']
    setIsLoggedIn(false)
  }

  return { isLoggedIn, loading, login, logout }
}
